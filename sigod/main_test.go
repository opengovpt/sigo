package main

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"
)

// Stopping sigod waits for a running request, such as an import being sent, and only then signs out of SIGO.
func TestStoppingWaitsForARunningRequest(t *testing.T) {
	started, release, stopped := make(chan struct{}), make(chan struct{}), make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	returned := make(chan error, 1)
	go func() { returned <- serveOn(ctx, slog.New(slog.DiscardHandler), ln, h, func() { close(stopped) }) }()
	go http.Get("http://" + ln.Addr().String() + "/")
	<-started
	cancel()
	select {
	case <-returned:
		t.Fatal("sigod stopped while a request was running")
	case <-stopped:
		t.Fatal("sigod signed out of SIGO while a request was running")
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-returned:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("sigod did not stop once the request ended")
	}
	select {
	case <-stopped:
	default:
		t.Fatal("sigod did not sign out of SIGO")
	}
}
