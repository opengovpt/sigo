// Command sigod gives SIGO, the Portuguese state system for training actions and certificates, the API it
// never had. It signs in to SIGO for one entity and offers that entity's work as an HTTP API, described by an
// OpenAPI document generated from the code, and as MCP tools. Reads answer at once. A change answers with a
// preview, and runs only when a person confirms it, through SIGO's own Excel import.
//
//	sigod app        on your own computer: serve the API, and open sigod's page in your browser, where you sign
//	                 in to SIGO, read each prepared import and confirm it; sigod alone does the same
//	sigod serve      serve the API (and MCP at /mcp)
//	sigod openapi    print the OpenAPI document, for Postman or any client
//	sigod check      sign in, read every screen sigod uses, and report what changed in SIGO
//	sigod fake       serve a pretend SIGO on this machine, to try sigod without an account
//	sigod mcp        offer a running sigod's MCP tools on stdin and stdout, for AIs that start tools as programs
//
// sigod serve reads the SIGO account from SIGO_USER and SIGO_PASSWORD, and the API's two tokens from
// SIGOD_TOKEN (the reader's, for programs and AIs) and SIGOD_APPROVER_TOKEN (a person's, to confirm imports);
// sigod removes them from its environment at once. sigod app reads none: a person signs in on its page, and it
// makes both tokens for the run.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/opengovpt/sigo/sigod/internal/fake"
	"github.com/opengovpt/sigo/sigod/internal/web"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	// With no command, as when a person opens the program from their files, sigod runs as sigod app.
	cmd, args := "app", []string(nil)
	if len(os.Args) > 1 {
		cmd, args = os.Args[1], os.Args[2:]
	}
	ctx, stop := untilAskedToEnd(context.Background())
	defer stop()
	var err error
	switch cmd {
	case "app":
		err = runApp(ctx, log, args, os.Stderr)
	case "serve":
		err = serve(ctx, log, args)
	case "openapi":
		err = openapi(args)
	case "check":
		err = check(ctx, log, args)
	case "fake":
		err = pretend(ctx, log, args)
	case "mcp":
		err = stdio(ctx, args)
	default:
		err = fmt.Errorf("unknown command %q: sigod app | serve | openapi | check | fake | mcp", cmd)
	}
	if err != nil {
		log.Error(err.Error())
		os.Exit(1)
	}
}

// untilAskedToEnd is a context that ends when sigod is asked to: by Ctrl-C, by its service manager, or by the
// person closing its window, which sends SIGHUP. sigod then signs out of SIGO.
func untilAskedToEnd(ctx context.Context) (context.Context, context.CancelFunc) {
	asks := []os.Signal{os.Interrupt, syscall.SIGTERM}
	// Started under nohup, sigod goes on when its terminal closes, as any program does.
	if !signal.Ignored(syscall.SIGHUP) {
		asks = append(asks, syscall.SIGHUP)
	}
	return signal.NotifyContext(ctx, asks...)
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

// tokens reads the API's two tokens from the environment and removes them from it.
func tokens() (reader, approver string, err error) {
	reader, approver = os.Getenv("SIGOD_TOKEN"), os.Getenv("SIGOD_APPROVER_TOKEN")
	os.Unsetenv("SIGOD_TOKEN")
	os.Unsetenv("SIGOD_APPROVER_TOKEN")
	switch {
	case len(reader) < 24 || len(approver) < 24:
		return "", "", fmt.Errorf("set SIGOD_TOKEN and SIGOD_APPROVER_TOKEN, each at least 24 characters (openssl rand -hex 24)")
	case reader == approver:
		return "", "", fmt.Errorf("SIGOD_TOKEN and SIGOD_APPROVER_TOKEN must differ")
	}
	return reader, approver, nil
}

func serve(ctx context.Context, log *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:8080", "where to listen; put TLS in front of it")
	base := fs.String("sigo", "https://www.sigo.pt", "SIGO's address")
	fs.Parse(args)
	user, password, err := account()
	if err != nil {
		return err
	}
	reader, approver, err := tokens()
	if err != nil {
		return err
	}
	c, err := web.New(*base, user, password, log)
	if err != nil {
		return err
	}
	_, h := newService(c, reader, approver, log)
	return listen(ctx, log, *addr, h, func() { c.SignOut(context.Background()) })
}

// listen serves h until ctx ends. It then waits for the requests that are running, as an import a person
// confirmed must reach its end to be known, and calls stop, which signs out of SIGO.
func listen(ctx context.Context, log *slog.Logger, addr string, h http.Handler, stop func()) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return serveOn(ctx, log, ln, h, stop)
}

func serveOn(ctx context.Context, log *slog.Logger, ln net.Listener, h http.Handler, stop func()) error {
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), importTimeout+time.Minute)
		defer cancel()
		if err := srv.Shutdown(shut); err != nil {
			log.Error("stopped before every request ended", "err", err.Error())
		}
		if stop != nil {
			stop()
		}
	}()
	log.Info("listening", "addr", ln.Addr().String())
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-done
	return nil
}

// openapi prints the API's OpenAPI document, 3.1 or, for older tools, 3.0.
func openapi(args []string) error {
	fs := flag.NewFlagSet("openapi", flag.ExitOnError)
	v30 := fs.Bool("3.0", false, "write OpenAPI 3.0.3 instead of 3.1, for tools that do not read 3.1")
	server := fs.String("server", "", "sigod's public address, for platforms that call it from the document, such as GPT actions")
	fs.Parse(args)
	s, _ := newService(nil, "reader", "approver", slog.New(slog.DiscardHandler))
	if *server != "" {
		s.api.OpenAPI().Servers = []*huma.Server{{URL: *server}}
	}
	var b []byte
	var err error
	if *v30 {
		b, err = s.api.OpenAPI().Downgrade()
	} else {
		b, err = json.Marshal(s.api.OpenAPI())
	}
	if err != nil {
		return err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, b, "", "  "); err != nil {
		return err
	}
	out.WriteByte('\n')
	_, err = os.Stdout.Write(out.Bytes())
	return err
}

// pretend serves a fake SIGO with made-up rows, to try sigod without a SIGO account: its user and
// password are both "demo".
func pretend(ctx context.Context, log *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("fake", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:8081", "where to listen")
	fs.Parse(args)
	f, err := fake.New("demo", "demo")
	if err != nil {
		return err
	}
	f.Rows["Módulos"] = [][]string{{"DEM01", "Módulo de demonstração", "345", "Quantitativa", "7:00", "true"}, {"DEM02", "Outro módulo", "345", "Sem Avaliação", "3:30", "false"}}
	f.Rows["Cursos"] = [][]string{{"DEMO01", "Curso de demonstração", "345", "DEM01, DEM02", "10:30", "0", "true", "true"}}
	f.Rows["Ações de Formação"] = [][]string{{"10000001", "Entidade Exemplo", "Entidade Exemplo", "2027/01/05", "2027/01/06", "Curso de demonstração", "2027/01/04 - Em funcionamento", "0/0/-", "0"}}
	f.Rows["Formandos e Inscrições"] = [][]string{{"1000001", "123456789", "Ana Exemplo Teste", "00000000", "1990/03/14"}}
	f.Rows["Gestão de Inscrições"] = [][]string{{"1000001", "Ana Exemplo Teste", "00000000", "10000001", "2027/01/04", "Curso de demonstração", "Frequência", "Empregado"}}
	log.Info("a fake SIGO; sign in as demo, password demo", "sigo", "http://"+*addr)
	return listen(ctx, log, *addr, f, nil)
}
