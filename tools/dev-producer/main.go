package main

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/syumai/workers-go"
	"github.com/syumai/workers-go/cloudflare/queues"
)

const (
	// workerName はログに記録する worker 名。
	workerName = "dev-producer"
	// maxBodyBytes は投入する本文の最大バイト数。
	maxBodyBytes = 128 * 1024
)

// target は投入先キューと producer binding の対応。
type target struct {
	path    string
	binding string
	queue   string
}

// targets は投入先の一覧。
//
// パスで投入先を選べるようにして、各 consumer を単独で検証できるようにする。
var targets = []target{
	{path: "/main", binding: "MAIN_QUEUE", queue: "main-queue"},
	{path: "/rss", binding: "RSS_QUEUE", queue: "rss-queue"},
	{path: "/discord", binding: "DISCORD_QUEUE", queue: "discord-queue"},
}

func main() {
	producers := map[string]*queues.Producer{}
	for _, t := range targets {
		producer, err := queues.NewProducer(t.binding)
		if err != nil {
			log.Fatalf("failed to initialize %s producer: %v", t.binding, err)
		}
		producers[t.path] = producer
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", handler(producers))
	workers.Serve(mux)
}

// handler は投入リクエストを扱う。
//
// POST された本文はそのままキューへ:text content type のメッセージとして送信する。
// 不正な JSON でも投入できるため、リカバーログ経路の検証にも使える。
func handler(producers map[string]*queues.Producer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if r.Method == http.MethodGet {
			// GET は利用方法を返す。
			writeUsage(w)
			return
		}

		producer, ok := producers[path]
		if !ok {
			if path == "/" {
				path = "/main"
				producer, ok = producers[path]
			}
			if !ok {
				http.Error(w, "unknown target: "+r.URL.Path, http.StatusNotFound)
				return
			}
		}

		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		body, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes))
		if err != nil {
			http.Error(w, "failed to read request body", http.StatusBadRequest)
			return
		}
		defer r.Body.Close()

		if len(strings.TrimSpace(string(body))) == 0 {
			http.Error(w, "request body must not be empty", http.StatusBadRequest)
			return
		}

		if err := producer.SendText(string(body)); err != nil {
			http.Error(w, "failed to send message", http.StatusInternalServerError)
			return
		}

		w.WriteHeader(http.StatusAccepted)
		fmt.Fprintln(w, "message sent")
	}
}

// writeUsage は利用方法を出力する。
func writeUsage(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprint(w, "event-notifier dev producer (development only)\n\n")
	fmt.Fprint(w, "POST /main     -> main-queue (router)\n")
	fmt.Fprint(w, "POST /rss      -> rss-queue (rss-publisher)\n")
	fmt.Fprint(w, "POST /discord  -> discord-queue (discord-notifier)\n\n")
	fmt.Fprint(w, "The request body is sent as a text message (JSON string).\n")
}
