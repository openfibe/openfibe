package main

import "testing"

func TestQuitGuard(t *testing.T) {
	active := false
	var answer func(bool)
	calls := 0
	done := make(chan struct{})
	stop := make(chan struct{})
	g := quitGuard{shutdown: func() { <-stop }, running: func() bool { return active }, ask: func(cb func(bool)) { calls++; answer = cb }, quit: func() { close(done) }}
	if !g.allow() {
		t.Fatal("idle exit blocked")
	}
	active = true
	if g.allow() || g.allow() || calls != 1 {
		t.Fatal("missing or duplicate confirmation")
	}
	answer(false)
	if g.allow() || calls != 2 {
		t.Fatal("cancel did not reset prompt")
	}
	answer(true)
	active = false
	if g.allow() {
		t.Fatal("quit before shutdown")
	}
	close(stop)
	<-done
	if !g.allow() {
		t.Fatal("confirmed exit blocked")
	}
}
