package server

import (
	"log/slog"
	"runtime/debug"
	"time"
)

// safeGo runs fn on a new goroutine that cannot take the process down. A panic in a goroutine
// is not caught by gin's recovery or the scheduler's: it ends the whole server, and background
// work handles visitors' and plugins' data (images to optimize, webhook payloads, imports,
// remote responses). The panic is logged with its stack under name and the goroutine ends;
// fn's deferred calls still run. Every go statement in this package goes through safeGo or
// goBackground, except the few that only wait on a WaitGroup.
func safeGo(name string, fn func()) {
	go func() {
		defer recoverGoroutine(name)
		fn()
	}()
}

// recoverGoroutine is the deferred recover of safeGo and goBackground: it must be the deferred
// function itself for recover to stop the panic.
func recoverGoroutine(name string) {
	if r := recover(); r != nil {
		slog.Error("background goroutine panicked", "goroutine", name, "panic", r, "stack", string(debug.Stack()))
	}
}

// safeAfterFunc is time.AfterFunc whose callback cannot take the process down: the callback runs on
// its own goroutine like a go statement, so a panic in it is logged under name instead of ending the
// server (the same rule as safeGo).
func safeAfterFunc(name string, d time.Duration, fn func()) *time.Timer {
	return time.AfterFunc(d, func() {
		defer recoverGoroutine(name)
		fn()
	})
}
