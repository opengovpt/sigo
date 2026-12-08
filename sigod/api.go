package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/opengovpt/sigo/sigod/internal/web"
)

// version is the module's version, as go install records it.
func version() string {
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		return bi.Main.Version
	}
	return "(devel)"
}

// instructions tell an AI how sigod's tools fit together.
const instructions = `These tools work in SIGO, the Portuguese state system for training actions, trainees and their certificates, for one training entity, with that entity's account.

Reads answer from SIGO at once. Finding trainees or enrolments needs one of their numbers or a name. A result with "partial": true may miss rows: narrow the filters. sigo_get_list gives SIGO's code lists, such as the CNAEF areas, countries, concelhos and funding systems, whose codes the imports take.

To add modules, courses, training actions or trainees to SIGO, prepare an import. When the rows come from the user's file, map its columns to the rows, take the codes from sigo_get_list, and ask the user rather than guess. sigod checks every row and answers with each problem, named by its field, or with a preview. Nothing reaches SIGO until a person confirms the preview with their own token at its confirm address: no tool can confirm, and you must never ask for that token. Give the person the preview's id and the addresses of its file and of its confirmation, which are relative to sigod's address, and let them decide. sigo_get_import then shows whether the import was sent and what SIGO answered.

The rows and the reads hold people's personal data: show the user only what the task needs.

Enrolments and results cannot be imported: a person types them in SIGO.`

// maxBody is the most a request body may hold, over HTTP and over MCP: about 2,500 trainees.
const maxBody = 1 << 20

// Errors never repeat what was sent: a value may be a person's NIF, name or birth date.
func init() {
	// sigod always answers a list, empty or not: saying so keeps the schemas plain for every AI platform.
	huma.DefaultArrayNullable = false
	newError := huma.NewError
	huma.NewError = func(status int, msg string, errs ...error) huma.StatusError {
		for _, e := range errs {
			var d *huma.ErrorDetail
			if errors.As(e, &d) {
				d.Value = nil
			}
		}
		return newError(status, msg, errs...)
	}
}

// service is sigod's API. Each operation is an HTTP endpoint, described in the OpenAPI document generated from
// this code and, unless it changes SIGO, an MCP tool with the same input. Two tokens open it: the reader's
// reads and prepares imports; the approver's, a person's, also confirms them. MCP takes only the reader's.
type service struct {
	mu       sync.RWMutex
	client   *web.Client // nil in sigod app until a person signs in on its page
	approver string      // in sigod app, a new one after each sign-out
	imports  *previews
	reader   string
	mux      *http.ServeMux
	unlogged func(*http.Request) bool // sigod app: what its page asks every few seconds, when it works
	api      huma.API
	mcp      *mcp.Server
	log      *slog.Logger
}

// person is the approver's token.
func (s *service) person() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.approver
}

// sigo is the session in SIGO, when there is one.
func (s *service) sigo() (*web.Client, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.client == nil {
		return nil, huma.Error409Conflict("sigod is not signed in to SIGO yet: a person signs in on sigod's page")
	}
	return s.client, nil
}

func (s *service) setClient(c *web.Client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.client = c
}

// begin marks a pending preview as sending and returns the session that will send it.
func (s *service) begin(id string) (*web.Client, *preview, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.client == nil {
		return nil, nil, huma.Error409Conflict("sigod is not signed in to SIGO yet: a person signs in on sigod's page")
	}
	p, err := s.imports.take(id)
	return s.client, p, err
}

// endSession forgets the session and returns it, to sign out of SIGO; nil when there was none. It refuses
// while an import is on its way. What belonged to the session ends with it: the approver's token, which went
// to the person who signed in, and the prepared imports, which the next account's person did not ask for.
func (s *service) endSession() (*web.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client == nil {
		return nil, nil
	}
	if s.imports.sending() {
		return nil, huma.Error409Conflict("an import is on its way to SIGO: wait for its end")
	}
	c := s.client
	s.client, s.approver = nil, secret()
	s.imports.clear()
	return c, nil
}

func newService(client *web.Client, reader, approver string, log *slog.Logger) (*service, http.Handler) {
	mux := http.NewServeMux()
	config := huma.DefaultConfig("sigod", version())
	config.Info.Description = "SIGO's work for one training entity, as an API. Reads answer at once. " +
		"An import answers with a preview, and is sent to SIGO, through SIGO's own Excel import, only when a person confirms it."
	config.Info.License = &huma.License{Name: "Apache-2.0", URL: "https://www.apache.org/licenses/LICENSE-2.0"}
	config.DocsPath, config.SchemasPath, config.CreateHooks = "", "", nil
	config.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"bearer": {Type: "http", Scheme: "bearer", Description: "The reader's token, or the approver's to confirm an import."},
	}
	config.Security = []map[string][]string{{"bearer": {}}}
	s := &service{client: client, imports: newPreviews(), reader: reader, approver: approver, log: log,
		mux: mux, api: humago.New(mux, config), mcp: mcp.NewServer(&mcp.Implementation{Name: "sigod", Version: version()}, &mcp.ServerOptions{Instructions: instructions})}
	s.api.UseMiddleware(s.authorize)
	s.reads()
	s.importOps()
	mux.Handle("/mcp", s.mcpOnly(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s.mcp },
		// The bearer token guards /mcp. The SDK's own check refuses a Host other than localhost, which a TLS
		// proxy in front of sigod passes on.
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, DisableLocalhostProtection: true})))
	return s, s.logRequests(mux)
}

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func bearer(h string) string {
	t, ok := strings.CutPrefix(h, "Bearer ")
	if !ok {
		return ""
	}
	return strings.TrimSpace(t)
}

// approve marks an operation that changes SIGO: it takes the approver's token, and is no MCP tool.
const approve = "approve"

func (s *service) authorize(ctx huma.Context, next func(huma.Context)) {
	t := bearer(ctx.Header("Authorization"))
	needs, _ := ctx.Operation().Metadata[approve].(bool)
	switch {
	case same(t, s.person()):
		next(ctx)
	case same(t, s.reader) && !needs:
		next(ctx)
	case same(t, s.reader):
		huma.WriteErr(s.api, ctx, http.StatusForbidden, "this takes the approver's token, a person's: the reader's does not confirm an import")
	default:
		ctx.SetHeader("WWW-Authenticate", "Bearer")
		huma.WriteErr(s.api, ctx, http.StatusUnauthorized, "a token is needed")
	}
}

// mcpOnly opens MCP to the reader's token only: the approver's belongs to a person, not to an AI.
func (s *service) mcpOnly(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch t := bearer(r.Header.Get("Authorization")); {
		case same(t, s.reader):
			r.Body = http.MaxBytesReader(w, r.Body, maxBody+64<<10)
			h.ServeHTTP(w, r)
		case same(t, s.person()):
			http.Error(w, "MCP takes the reader's token: the approver's is a person's, to confirm imports", http.StatusForbidden)
		default:
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "a token is needed", http.StatusUnauthorized)
		}
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) { w.status = code; w.ResponseWriter.WriteHeader(code) }

// logRequests logs each request's method, path and status: never its query, body or headers, which hold
// people's data and tokens.
func (s *service) logRequests(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{w, http.StatusOK}
		h.ServeHTTP(sw, r)
		if s.unlogged != nil && sw.status < 400 && s.unlogged(r) {
			return
		}
		s.log.Info("request", "method", r.Method, "path", r.URL.Path, "status", sw.status, "ms", time.Since(start).Milliseconds())
	})
}

// add registers an operation as an HTTP endpoint and, when tool is set, as the MCP tool sigo_<operation id>,
// whose input is the operation's parameters or its body, and whose output is its body.
func add[I, O any](s *service, op huma.Operation, tool bool, run func(context.Context, *I) (*O, error)) {
	op.MaxBodyBytes = maxBody
	huma.Register(s.api, op, func(ctx context.Context, in *I) (*O, error) {
		out, err := run(ctx, in)
		return out, s.httpError(err)
	})
	if !tool {
		return
	}
	t := reflect.TypeFor[I]()
	body, hasBody := t.FieldByName("Body")
	if hasBody {
		t = body.Type
	}
	reg := s.api.OpenAPI().Components.Schemas
	// huma has already registered each body, under its parent type's name; a hint names only a type it has
	// not seen, such as a struct of parameters, and must differ between operations.
	in, out := op.OperationID+"Request", op.OperationID+"Response"
	rules := reg.Schema(t, false, in)
	result, _ := reflect.TypeFor[O]().FieldByName("Body")
	read := op.Method == http.MethodGet
	// No tool changes SIGO: reads read it, and a prepared import waits for a person. Only the reads of the
	// entity's work reach SIGO; the lists and the previews live in sigod.
	world := strings.HasPrefix(op.OperationID, "list-") || strings.HasPrefix(op.OperationID, "find-")
	s.mcp.AddTool(&mcp.Tool{Name: "sigo_" + strings.ReplaceAll(op.OperationID, "-", "_"), Title: op.Summary, Description: op.Description,
		InputSchema: inline(reg, t, in), OutputSchema: inline(reg, result.Type, out),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: read, IdempotentHint: read, DestructiveHint: new(false), OpenWorldHint: new(world)}},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in := new(I)
			target := any(in)
			if hasBody {
				target = reflect.ValueOf(in).Elem().FieldByName("Body").Addr().Interface()
			}
			args := req.Params.Arguments
			if len(args) == 0 || string(args) == "null" {
				args = json.RawMessage("{}")
			}
			// The arguments meet the same rules as the HTTP request's: lengths, patterns, enums, limits.
			var raw any
			if err := json.Unmarshal(args, &raw); err != nil {
				return toolError(huma.Error400BadRequest("the arguments are not JSON")), nil
			}
			res := &huma.ValidateResult{}
			huma.Validate(reg, rules, huma.NewPathBuffer(make([]byte, 0, 128), 0), huma.ModeWriteToServer, raw, res)
			if len(res.Errors) > 0 {
				return toolError(huma.Error422UnprocessableEntity("validation failed", res.Errors...)), nil
			}
			if err := json.Unmarshal(args, target); err != nil {
				return toolError(huma.Error400BadRequest("the arguments do not fit the tool's input")), nil
			}
			out, err := run(ctx, in)
			if err != nil {
				return toolError(s.httpError(err)), nil
			}
			b := reflect.ValueOf(out).Elem().FieldByName("Body").Interface()
			j, err := json.Marshal(b)
			if err != nil {
				return nil, err
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(j)}}, StructuredContent: json.RawMessage(j)}, nil
		})
}

func toolError(err error) *mcp.CallToolResult {
	text := err.Error()
	var m *huma.ErrorModel
	if errors.As(err, &m) {
		if b, e := json.Marshal(m); e == nil {
			text = string(b)
		}
	}
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

// httpError turns SIGO's failures into 502s; errors already carrying a status pass through.
func (s *service) httpError(err error) error {
	if err == nil {
		return nil
	}
	var se huma.StatusError
	if errors.As(err, &se) {
		return err
	}
	if errors.Is(err, web.ErrRefused) {
		s.log.Error("sigod refused its own request", "err", err.Error())
		return huma.Error500InternalServerError("sigod refused to send a request to SIGO; this is a bug")
	}
	if errors.Is(err, web.ErrSignedOut) {
		return huma.Error409Conflict("sigod signed out of SIGO: a person signs in on sigod's page")
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return huma.Error504GatewayTimeout("SIGO did not answer in time")
	}
	return huma.Error502BadGateway(fmt.Sprintf("SIGO: %v", err))
}

// inline is the JSON Schema of t with every reference written out, as MCP clients need it.
func inline(reg huma.Registry, t reflect.Type, hint string) map[string]any {
	var m map[string]any
	b, _ := json.Marshal(reg.Schema(t, false, hint))
	json.Unmarshal(b, &m)
	defs := reg.Map()
	var walk func(any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case map[string]any:
			if ref, ok := x["$ref"].(string); ok {
				if d, ok := defs[strings.TrimPrefix(ref, "#/components/schemas/")]; ok {
					var dm map[string]any
					b, _ := json.Marshal(d)
					json.Unmarshal(b, &dm)
					return walk(dm)
				}
			}
			for k, e := range x {
				x[k] = walk(e)
			}
			return x
		case []any:
			for i, e := range x {
				x[i] = walk(e)
			}
			return x
		}
		return v
	}
	walk(m)
	return m
}
