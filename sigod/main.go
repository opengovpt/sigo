// Command sigod gives SIGO, the Portuguese state system for training actions and certificates, the API it
// never had. It signs in to SIGO for one entity and offers that entity's work as an HTTP API, described by an
// OpenAPI document generated from the code, and as MCP tools. Reads answer at once. A change answers with a
// preview, and runs only when a person confirms it, through SIGO's own Excel import.
//
//	sigod serve      serve the API (and MCP at /mcp)
//	sigod openapi    print the OpenAPI document, for Postman or any client
//	sigod check      sign in, read every screen sigod uses, and report what changed in SIGO
//	sigod fake       serve a pretend SIGO on this machine, to try sigod without an account
//
// The SIGO account is read from SIGO_USER and SIGO_PASSWORD, and removed from the environment at once.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: sigod serve | openapi | check | fake")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	switch cmd, args := os.Args[1], os.Args[2:]; cmd {
	case "check":
		err = check(ctx, log, args)
	default:
		err = fmt.Errorf("unknown command %q", cmd)
	}
	if err != nil {
		log.Error(err.Error())
		os.Exit(1)
	}
}

// account reads SIGO's user and password from the environment and removes them from it.
func account() (user, password string, err error) {
	user, password = os.Getenv("SIGO_USER"), os.Getenv("SIGO_PASSWORD")
	os.Unsetenv("SIGO_USER")
	os.Unsetenv("SIGO_PASSWORD")
	if user == "" || password == "" {
		return "", "", fmt.Errorf("set SIGO_USER and SIGO_PASSWORD")
	}
	return user, password, nil
}
