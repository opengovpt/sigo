package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/danielgtaylor/huma/v2"

	"github.com/opengovpt/sigo"
	"github.com/opengovpt/sigo/sigod/internal/web"
)

// Preview is an import sigod prepared: the file SIGO's import box will receive, waiting for a person.
type Preview struct {
	ID      string      `json:"id"`
	Kind    string      `json:"kind" enum:"modules,courses,actions,trainees"`
	Screen  string      `json:"screen" doc:"The SIGO screen whose import box receives the file."`
	Rows    int         `json:"rows"`
	File    string      `json:"file,omitempty" doc:"Where to download the file, relative to sigod's address, to look at it before confirming; gone once sent."`
	SHA256  string      `json:"sha256" doc:"The file's SHA-256."`
	Status  string      `json:"status" enum:"pending,sending,sent,failed" doc:"pending until a person confirms; sent once SIGO took the file; failed when sending did not work, and then look at SIGO before preparing it again."`
	Expires time.Time   `json:"expires" doc:"When sigod forgets the preview. It keeps previews in memory only."`
	Confirm string      `json:"confirm" doc:"Where a person POSTs, relative to sigod's address and with the approver's token, to send the file to SIGO."`
	SIGO    *web.Answer `json:"sigo,omitempty" doc:"What SIGO answered."`
	Error   string      `json:"error,omitempty"`
}

// importTimeout is how long sigod gives SIGO to take an import.
const importTimeout = 5 * time.Minute

// kinds are the four imports, with the screen that takes each.
var kinds = map[string]struct{ screen, file string }{
	"modules":  {"Módulos", "modulos.xlsx"},
	"courses":  {"Cursos", "cursos.xlsx"},
	"actions":  {"Ações de Formação", "acoes.xlsx"},
	"trainees": {"Formandos e Inscrições", "formandos.xlsx"},
}

// previews keeps prepared imports in memory, never on disk: they hold people's data.
type previews struct {
	mu  sync.Mutex
	m   map[string]*preview
	ttl time.Duration
}

type preview struct {
	Preview
	file  []byte
	cols  []string // the rows as a table, for the person who confirms to read
	cells [][]string
}

func newPreviews() *previews { return &previews{m: map[string]*preview{}, ttl: 24 * time.Hour} }

func (ps *previews) add(kind string, rows int, file []byte, cols []string, cells [][]string) Preview {
	b := make([]byte, 16)
	rand.Read(b)
	id := hex.EncodeToString(b)
	sum := sha256.Sum256(file)
	p := &preview{Preview{ID: id, Kind: kind, Screen: kinds[kind].screen, Rows: rows,
		File: "/v1/imports/" + id + "/file", SHA256: hex.EncodeToString(sum[:]), Status: "pending",
		Expires: time.Now().Add(ps.ttl).UTC().Truncate(time.Second), Confirm: "/v1/imports/" + id + "/confirm"}, file, cols, cells}
	ps.mu.Lock()
	defer ps.mu.Unlock()
	ps.sweep()
	ps.m[id] = p
	return p.Preview
}

func (ps *previews) sweep() {
	now := time.Now()
	for id, p := range ps.m {
		if now.After(p.Expires) && p.Status != "sending" {
			delete(ps.m, id)
		}
	}
}

func (ps *previews) get(id string) (*preview, error) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	ps.sweep()
	p, ok := ps.m[id]
	if !ok {
		return nil, huma.Error404NotFound("no such preview: it may have expired, or sigod restarted")
	}
	c := *p
	return &c, nil
}

// clear forgets every preview.
func (ps *previews) clear() {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	clear(ps.m)
}

// list returns every preview, the newest first, without the files SIGO sent back: each is read with its preview.
func (ps *previews) list() []Preview {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	ps.sweep()
	out := make([]Preview, 0, len(ps.m))
	for _, p := range ps.m {
		v := p.Preview
		if v.SIGO != nil {
			a := *v.SIGO
			a.File, v.SIGO = nil, &a
		}
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b Preview) int {
		if c := b.Expires.Compare(a.Expires); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// sending tells whether an import is on its way to SIGO.
func (ps *previews) sending() bool {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	for _, p := range ps.m {
		if p.Status == "sending" {
			return true
		}
	}
	return false
}

// take marks a pending preview as sending, so that it is sent once, and returns its file.
func (ps *previews) take(id string) (*preview, error) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	ps.sweep()
	p, ok := ps.m[id]
	if !ok {
		return nil, huma.Error404NotFound("no such preview: it may have expired, or sigod restarted")
	}
	if p.Status != "pending" {
		return nil, huma.Error409Conflict("this preview is " + p.Status + "; an import is sent once")
	}
	p.Status = "sending"
	c := *p
	return &c, nil
}

// finish records SIGO's answer, and drops the file and its rows: sigod keeps no copy of what it sent.
func (ps *previews) finish(id string, a *web.Answer, err error) Preview {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	p := ps.m[id]
	p.file, p.File, p.cols, p.cells = nil, "", nil, nil
	if err != nil {
		p.Status, p.Error = "failed", err.Error()
	} else {
		p.Status, p.SIGO = "sent", a
	}
	return p.Preview
}

// The import rows, as the API takes them. Each becomes the library's row of the same name; dates are
// written 2006-01-02.
type (
	ModuleRow struct {
		Code        string `json:"code" doc:"Up to 8 characters, no spaces."`
		Area        string `json:"area" doc:"The CNAEF area, such as 345: a code of SIGO's list areas."`
		Name        string `json:"name" doc:"Up to 150 characters."`
		Active      bool   `json:"active,omitempty"`
		Assessment  string `json:"assessment" enum:"SA,QL,QT" doc:"SA (Sem Avaliação), QL (Qualitativa) or QT (Quantitativa)."`
		Minutes     int    `json:"minutes" minimum:"1"`
		Description string `json:"description,omitempty" doc:"Up to 500 characters."`
	}
	CourseRow struct {
		Code           string   `json:"code" doc:"Up to 8 characters, no spaces."`
		Area           string   `json:"area" doc:"The CNAEF area, such as 345: a code of SIGO's list areas."`
		Name           string   `json:"name" doc:"Up to 150 characters."`
		Active         bool     `json:"active,omitempty"`
		Scale          string   `json:"scale" enum:"0..20,0..5,0..100"`
		FinalGrade     bool     `json:"finalGrade,omitempty" doc:"Exige Nota Final."`
		FullValidation bool     `json:"fullValidation,omitempty" doc:"Exige Validação Curricular Completa."`
		Objectives     string   `json:"objectives,omitempty" doc:"Up to 1000 characters."`
		Modules        []string `json:"modules" doc:"Its modules' codes, in order."`
	}
	ActionRow struct {
		Start      string   `json:"start" format:"date"`
		End        string   `json:"end" format:"date"`
		Course     string   `json:"course" doc:"The code of one of the entity's active courses."`
		Regime     string   `json:"regime" enum:"D,P,M" doc:"D (Diurno), P (Pós-laboral) or M (Misto)."`
		Plan       []string `json:"plan" doc:"The modules' codes, in order; may differ from the course's."`
		Funding    string   `json:"funding,omitempty" doc:"A funding system's code: a code of SIGO's list funding."`
		Venue      string   `json:"venue,omitempty" doc:"Where the training takes place, when not at the entity; then the address is needed."`
		PostalCode string   `json:"postalCode,omitempty"`
		Street     string   `json:"street,omitempty"`
		Locality   string   `json:"locality,omitempty"`
	}
	TraineeRow struct {
		Name               string `json:"name" doc:"The full name, up to 100 characters."`
		BirthDate          string `json:"birthDate" format:"date"`
		Sex                string `json:"sex" enum:"F,M"`
		Document           string `json:"document" enum:"C,P,A,M" doc:"C (Identificação Civil), P (Passaporte), A (Autorização de Residência), M (Militar)."`
		DocumentNumber     string `json:"documentNumber" doc:"For a Cartão de Cidadão, its whole number, such as 12345678 9 ZW4."`
		DocumentSubtype    string `json:"documentSubtype,omitempty" doc:"For an Autorização de Residência: a code of SIGO's list documentSubtypes."`
		DocumentValidUntil string `json:"documentValidUntil,omitempty" format:"date"`
		IssuedBy           string `json:"issuedBy,omitempty" doc:"For a military card or a residence permit: a code of SIGO's list issuers."`
		IssuedOn           string `json:"issuedOn,omitempty" format:"date"`
		NIF                string `json:"nif,omitempty" pattern:"^[0-9]{9}$"`
		NISS               string `json:"niss,omitempty"`
		Nationality        string `json:"nationality" doc:"A code of SIGO's list countries; XX with otherNationality."`
		OtherNationality   string `json:"otherNationality,omitempty"`
		Origin             string `json:"origin" doc:"The country of origin, a code of SIGO's list countries; XX with otherOrigin."`
		OtherOrigin        string `json:"otherOrigin,omitempty"`
		Birthplace         string `json:"birthplace,omitempty" doc:"For a person born in Portugal, a concelho's code: a code of SIGO's list concelhos."`
		Phone              string `json:"phone,omitempty"`
		Email              string `json:"email,omitempty"`
		GuardianSIGO       string `json:"guardianSIGO,omitempty" doc:"For a minor, the guardian's SIGO number."`
		GuardianSchooling  string `json:"guardianSchooling,omitempty" doc:"For a minor, the guardian's schooling: a code of SIGO's list schooling."`
		PostalCode         string `json:"postalCode,omitempty"`
		Street             string `json:"street,omitempty"`
		Locality           string `json:"locality,omitempty"`
	}
)

type (
	modulesIn struct {
		Body struct {
			Rows []ModuleRow `json:"rows" minItems:"1" maxItems:"5000"`
		}
	}
	coursesIn struct {
		Body struct {
			Rows []CourseRow `json:"rows" minItems:"1" maxItems:"5000"`
		}
	}
	actionsImportIn struct {
		Body struct {
			Rows []ActionRow `json:"rows" minItems:"1" maxItems:"5000"`
		}
	}
	traineesImportIn struct {
		Body struct {
			Rows []TraineeRow `json:"rows" minItems:"1" maxItems:"5000"`
		}
	}
	idIn struct {
		ID string `path:"id" json:"id" doc:"The preview's id."`
	}
	previewOut struct {
		Body Preview
	}
	fileOut struct {
		ContentType        string `header:"Content-Type"`
		ContentDisposition string `header:"Content-Disposition"`
		Body               []byte
	}
)

const prepareNote = " Nothing is sent to SIGO: the answer is a preview, whose file a person can download, and which only a person confirms, with the approver's token."

func (s *service) importOps() {
	tags := []string{"Import"}
	op := func(kind, what string) huma.Operation {
		return huma.Operation{OperationID: "prepare-" + kind + "-import", Method: http.MethodPost, Path: "/v1/imports/" + kind,
			DefaultStatus: http.StatusCreated, Tags: tags, Summary: "Prepare an import of " + what,
			Description: "Checks the rows against SIGO's rules and lists and writes the file of SIGO's import box on the screen " + kinds[kind].screen + "." + prepareNote}
	}
	add(s, op("modules", "modules"), true, func(ctx context.Context, in *modulesIn) (*previewOut, error) {
		rows := make([]sigo.ImportModule, len(in.Body.Rows))
		for i, r := range in.Body.Rows {
			rows[i] = sigo.ImportModule(r)
		}
		return s.prepare("modules", in.Body.Rows, func(b *bytes.Buffer) error { return sigo.WriteModules(b, rows) })
	})
	add(s, op("courses", "courses"), true, func(ctx context.Context, in *coursesIn) (*previewOut, error) {
		rows := make([]sigo.ImportCourse, len(in.Body.Rows))
		for i, r := range in.Body.Rows {
			rows[i] = sigo.ImportCourse(r)
		}
		return s.prepare("courses", in.Body.Rows, func(b *bytes.Buffer) error { return sigo.WriteCourses(b, rows) })
	})
	add(s, op("actions", "training actions"), true, func(ctx context.Context, in *actionsImportIn) (*previewOut, error) {
		rows := make([]sigo.ImportAction, len(in.Body.Rows))
		for i, r := range in.Body.Rows {
			rows[i] = sigo.ImportAction{Start: date(r.Start), End: date(r.End), Course: r.Course,
				Regime: r.Regime, Plan: r.Plan, Funding: r.Funding, Venue: r.Venue, PostalCode: r.PostalCode, Street: r.Street, Locality: r.Locality}
		}
		return s.prepare("actions", in.Body.Rows, func(b *bytes.Buffer) error { return sigo.WriteActions(b, rows) })
	})
	add(s, op("trainees", "trainees"), true, func(ctx context.Context, in *traineesImportIn) (*previewOut, error) {
		rows := make([]sigo.ImportTrainee, len(in.Body.Rows))
		for i, r := range in.Body.Rows {
			rows[i] = sigo.ImportTrainee{Name: r.Name, BirthDate: date(r.BirthDate), Sex: r.Sex, Document: r.Document,
				DocumentNumber: r.DocumentNumber, DocumentSubtype: r.DocumentSubtype, DocumentValidUntil: date(r.DocumentValidUntil),
				IssuedBy: r.IssuedBy, IssuedOn: date(r.IssuedOn), NIF: r.NIF, NISS: r.NISS, Nationality: r.Nationality,
				OtherNationality: r.OtherNationality, Origin: r.Origin, OtherOrigin: r.OtherOrigin, Birthplace: r.Birthplace, Phone: r.Phone,
				Email: r.Email, GuardianSIGO: r.GuardianSIGO, GuardianSchooling: r.GuardianSchooling, PostalCode: r.PostalCode, Street: r.Street, Locality: r.Locality}
		}
		return s.prepare("trainees", in.Body.Rows, func(b *bytes.Buffer) error { return sigo.WriteTrainees(b, rows) })
	})
	add(s, huma.Operation{OperationID: "get-import", Method: http.MethodGet, Path: "/v1/imports/{id}", Tags: tags,
		Summary:     "Get a prepared import",
		Description: "The preview, and once a person confirmed it, what SIGO answered."},
		true, func(ctx context.Context, in *idIn) (*previewOut, error) {
			p, err := s.imports.get(in.ID)
			if err != nil {
				return nil, err
			}
			return &previewOut{p.Preview}, nil
		})
	add(s, huma.Operation{OperationID: "get-import-file", Method: http.MethodGet, Path: "/v1/imports/{id}/file", Tags: tags,
		Summary:     "Download a prepared import's file",
		Description: "The Excel file sigod will send through SIGO's import box, to look at before confirming. Gone once sent: sigod keeps no copy.",
		Responses: map[string]*huma.Response{"200": {Description: "The import file", Content: map[string]*huma.MediaType{
			"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet": {Schema: &huma.Schema{Type: "string", Format: "binary"}}}}}},
		false, func(ctx context.Context, in *idIn) (*fileOut, error) {
			p, err := s.imports.get(in.ID)
			if err != nil {
				return nil, err
			}
			if p.file == nil {
				return nil, huma.Error404NotFound("the file was sent, and sigod keeps no copy")
			}
			return &fileOut{"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
				`attachment; filename="` + kinds[p.Kind].file + `"`, p.file}, nil
		})
	add(s, huma.Operation{OperationID: "confirm-import", Method: http.MethodPost, Path: "/v1/imports/{id}/confirm", Tags: tags,
		Summary: "Confirm a prepared import, and send it to SIGO",
		Description: "A person's confirmation, with the approver's token: sigod opens the import's screen in SIGO, chooses the file " +
			"and clicks Gravar, as a person would, once. It is the one way sigod changes SIGO, and it is not an MCP tool.",
		Metadata: map[string]any{approve: true}},
		false, func(ctx context.Context, in *idIn) (*previewOut, error) {
			c, p, err := s.begin(in.ID)
			if err != nil {
				return nil, err
			}
			// The import runs to its end even if the caller goes away, so that its outcome is known.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), importTimeout)
			defer cancel()
			s.log.Info("sending an import a person confirmed", "kind", p.Kind, "rows", p.Rows, "sha256", p.SHA256)
			var confirmed [sha256.Size]byte
			hex.Decode(confirmed[:], []byte(p.SHA256))
			a, err := c.Import(ctx, p.Screen, kinds[p.Kind].file, p.file, confirmed)
			var ans *web.Answer
			if err == nil {
				ans = &a
			}
			return &previewOut{s.imports.finish(p.ID, ans, s.httpError(err))}, nil
		})
}

// prepare writes an import file and keeps it as a preview, with rows, the API's rows it came from, as a table;
// or answers 422 naming every problem.
func (s *service) prepare(kind string, rows any, write func(*bytes.Buffer) error) (*previewOut, error) {
	// An import belongs to the session it is prepared in, and waits for that session's person.
	if _, err := s.sigo(); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	err := write(&b)
	var problems sigo.Problems
	if errors.As(err, &problems) {
		details := make([]error, len(problems))
		for i, p := range problems {
			details[i] = &huma.ErrorDetail{Location: locate(p.Field), Message: p.Message}
		}
		return nil, huma.Error422UnprocessableEntity("the rows are not ready for SIGO", details...)
	}
	if err != nil {
		return nil, err
	}
	cols, cells := tabulate(rows)
	return &previewOut{s.imports.add(kind, len(cells), b.Bytes(), cols, cells)}, nil
}

// tabulate writes rows, a slice of the API's import rows, as a table a person can read: a column for each
// field some row fills, named as the API names it.
func tabulate(rows any) (cols []string, cells [][]string) {
	v := reflect.ValueOf(rows)
	t := v.Type().Elem()
	all := make([][]string, v.Len())
	used := make([]bool, t.NumField())
	for i := range all {
		all[i] = make([]string, t.NumField())
		for j := range all[i] {
			var c string
			switch f := v.Index(i).Field(j); f.Kind() {
			case reflect.Bool:
				c = strconv.FormatBool(f.Bool())
			case reflect.Int:
				c = strconv.FormatInt(f.Int(), 10)
			case reflect.Slice:
				c = strings.Join(f.Interface().([]string), ", ")
			default:
				c = f.String()
			}
			all[i][j] = c
			used[j] = used[j] || c != ""
		}
	}
	for j, u := range used {
		if u {
			name, _, _ := strings.Cut(t.Field(j).Tag.Get("json"), ",")
			cols = append(cols, name)
		}
	}
	cells = make([][]string, len(all))
	for i, row := range all {
		cells[i] = make([]string, 0, len(cols))
		for j, u := range used {
			if u {
				cells[i] = append(cells[i], row[j])
			}
		}
	}
	return cols, cells
}

// date reads a day of the API: huma has checked that it is one, written 2006-01-02. An empty one is the zero time.
func date(s string) time.Time {
	t, _ := time.Parse(time.DateOnly, s)
	return t
}

var rowField = regexp.MustCompile(`^\w+\[(\d+)\]\.?(.*)$`)

// locate turns the library's field path, such as Trainees[2].NIF, into the API's, body.rows[2].nif.
func locate(field string) string {
	m := rowField.FindStringSubmatch(field)
	if m == nil {
		return "body." + lowerCamel(field)
	}
	loc := "body.rows[" + m[1] + "]"
	if m[2] != "" {
		loc += "." + lowerCamel(m[2])
	}
	return loc
}

// lowerCamel writes a Go name as the API's JSON names are: NIF as nif, PostalCode as postalCode.
func lowerCamel(s string) string {
	r := []rune(s)
	n := 0
	for n < len(r) && unicode.IsUpper(r[n]) {
		n++
	}
	if n > 1 && n < len(r) && unicode.IsLower(r[n]) {
		n--
	}
	return strings.ToLower(string(r[:n])) + string(r[n:])
}
