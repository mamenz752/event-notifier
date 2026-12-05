module github.com/mamenz752/event-notifier/workers/discord-notifier

go 1.24.0

require (
	github.com/mamenz752/event-notifier/packages/shared v0.0.0
	github.com/syumai/workers-go v0.36.0
)

replace github.com/mamenz752/event-notifier/packages/shared => ../../packages/shared
