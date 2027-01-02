package server

import (
	"log/slog"
	"runtime/debug"
)

func (srv *Server) recoverGoroutine(name string) {
	if r := recover(); r != nil {
		srv.logPanic(name, r)
	}
}

func (srv *Server) logPanic(name string, r any) {
	stack := string(debug.Stack())
	if srv != nil && srv.conf.Log != nil {
		srv.conf.Log.Error("goroutine panicked", "goroutine", name, "panic", r, "stack", stack)
		return
	}
	slog.Error("goroutine panicked", "goroutine", name, "panic", r, "stack", stack)
}
