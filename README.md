# sigo

Go toolkit that gives **SIGO** the API it never had. SIGO (*Sistema de Informação e Gestão da Oferta
Educativa e Formativa*, [sigo.pt](https://www.sigo.pt)) is the Portuguese state system where training
entities register courses, training actions and trainees, and where the *Certificado de Formação
Profissional* is issued. Its only interface is a website.

The toolkit has two parts:

- **The library**, `github.com/septagon-oss/sigo`, holds SIGO's types, checks, code lists and import files.
  It uses only Go's standard library and never contacts SIGO, so any Go program can import it.
- **The service, `sigod`**, signs in to SIGO for one entity and offers that entity's work as an HTTP API.
  The OpenAPI document is generated from the code, so Postman and any client can import it, and the same
  operations are MCP tools for AIs. Reads answer at once. A change answers with a preview, and runs only
  when a person confirms it, through SIGO's own Excel import.

This is an independent project, not made or endorsed by SIGO's operator. Each entity uses its own SIGO
account.

**Em português:** ver o [resumo](#resumo-em-português) no fim.

## The library

```go
rows := []sigo.ImportTrainee{{Name: "Ana Exemplo Teste", BirthDate: birthDate, Sex: "F", Document: "C",
	DocumentNumber: "00000000 0 ZZ0", NIF: "123456780", Nationality: "PT", Origin: "PT"}}
err := sigo.WriteTrainees(&file, rows)
var problems sigo.Problems
if errors.As(err, &problems) {
	for _, p := range problems {
		fmt.Println(p.Field, p.Message)
	}
}
// Trainees[0].DocumentNumber is not a valid Cartão de Cidadão number
// Trainees[0].NIF is not a valid NIF
// Trainees[0].Birthplace is required for a person born in Portugal
```

- **Import files.** `WriteModules`, `WriteCourses`, `WriteActions` and `WriteTrainees` write the Excel
  file that SIGO's import box takes on the screens Módulos, Cursos, Ações de Formação and Formandos e
  Inscrições. They check every row against SIGO's rules and code lists, and write nothing if any row is
  wrong. `Problems` lists every problem at once, each with a field path. `Templates` returns each file's
  sheets and headers as SIGO's own templates have them.
- **Code lists.** Countries, concelhos, document types and subtypes, issuers, funding systems, schooling,
  regimes, assessments, scales, and the CNAEF areas of
  [Portaria n.º 256/2005](https://diariodarepublica.pt/dr/detalhe/portaria/256-2005-572672) (`Areas`).
  Each is a `[]Code`, and `Find` looks a code up. `lists_gen.go` is generated from SIGO's templates by
  `internal/genlists`.
- **Checks.** `ValidNIF`, `ValidCC` (the Cartão de Cidadão check digits), `ValidPostalCode` and
  `ValidFullName`.

## sigod

| What | HTTP | MCP tool |
|---|---|---|
| The entity's modules, courses | `GET /v1/modules`, `GET /v1/courses` | `sigo_list_modules`, `sigo_list_courses` |
| Training actions, by code or start date | `GET /v1/actions` | `sigo_list_actions` |
| A trainee, by SIGO number, NIF, document or name | `GET /v1/trainees` | `sigo_find_trainees` |
| Enrolments, by trainee, action or dates | `GET /v1/enrolments` | `sigo_find_enrolments` |
| One of SIGO's code lists | `GET /v1/lists/{name}` | `sigo_get_list` |
| Prepare an import of modules, courses, actions or trainees | `POST /v1/imports/{kind}` | `sigo_prepare_{kind}_import` |
| A prepared import, and SIGO's answer | `GET /v1/imports/{id}` | `sigo_get_import` |
| The file of a prepared import, to look at | `GET /v1/imports/{id}/file` | |
| **Confirm an import: the one change** | `POST /v1/imports/{id}/confirm` | none |

SIGO shows at most 110 training actions per search. A result marked `"partial": true` may be missing
some, so narrow the filters.

### Run it

```sh
go install github.com/septagon-oss/sigo/sigod@latest
export SIGO_USER=… SIGO_PASSWORD=…              # the entity's SIGO account
export SIGOD_TOKEN=$(openssl rand -hex 24)          # for programs and AIs: reads and previews
export SIGOD_APPROVER_TOKEN=$(openssl rand -hex 24) # for the person who confirms imports
sigod serve                                         # listens on 127.0.0.1:8080
```

sigod reads these four variables and removes them from its environment. Keep them in a secret manager,
and run sigod with something like `sops exec-env` or your service manager's credentials. It listens
on the loopback address. Put TLS in front of it before you open it to a network.

To try it without a SIGO account, run `sigod fake`. It starts a pretend SIGO on 127.0.0.1:8081 with
made-up rows. Then run `sigod serve -sigo http://127.0.0.1:8081` with the user `demo` and the
password `demo`.

### Postman and other clients

A running sigod serves its OpenAPI 3.1 document at `/openapi.json`, without a token. `sigod openapi`
prints the same document, and `sigod openapi -3.0` prints it as OpenAPI 3.0 for tools that do not read
3.1. In Postman, choose **Import**, give it the file or the URL, set the collection's authorization to
**Bearer Token**, and use the reader's token. Client generators such as `oapi-codegen` take the same
document.

### AIs

Every operation except the file download and the confirmation is also an MCP tool, named `sigo_` and
the operation's id. Each tool has the operation's input and output schemas, and is marked as changing
nothing in SIGO. The server's instructions tell an AI how the tools fit together. An AI can read and
prepare imports. It cannot confirm one: no tool confirms, and `/mcp` refuses the approver's token. Give
AIs the reader's token. There are four ways in:

- **Claude on the web, desktop and mobile, and Cowork.** Claude reaches a connector from Anthropic's
  servers, so sigod needs a public HTTPS address; allow only
  [Anthropic's addresses](https://platform.claude.com/docs/en/api/ip-addresses) to reach it. In
  **Customize > Connectors**, add a custom connector with the address of `/mcp`. If the dialog offers an
  API key, choose it, send it as `Authorization: Bearer`, and paste the reader's token. Otherwise choose
  no sign-in and add the request header `Authorization` with the value `Bearer ` followed by the token.

- **MCP over HTTP**, at `/mcp`, for clients that take an address and a header, such as Claude Code,
  Cursor, VS Code, Gemini CLI and Codex. For Claude Code:

  ```sh
  claude mcp add --transport http sigo http://127.0.0.1:8080/mcp --header "Authorization: Bearer $SIGOD_TOKEN"
  ```

  Codex can read the token from the variable instead of storing it, in `~/.codex/config.toml`:

  ```toml
  [mcp_servers.sigo]
  url = "http://127.0.0.1:8080/mcp"
  bearer_token_env_var = "SIGOD_TOKEN"
  ```

- **MCP over stdio**, for clients that only start their tools as programs, such as Claude Desktop's
  configuration file. `sigod mcp` offers a running sigod's tools on stdin and stdout. It takes the
  reader's token from `SIGOD_TOKEN`, needs no SIGO account, and sends the token only over https or on
  this machine. Give the program's full path, as such clients may not search your `PATH`:

  ```json
  {"mcpServers": {"sigo": {"command": "/home/you/go/bin/sigod",
    "args": ["mcp", "-url", "http://127.0.0.1:8080/mcp"], "env": {"SIGOD_TOKEN": "…"}}}}
  ```

- **OpenAPI actions**, for platforms that build tools from an OpenAPI document, such as custom GPTs.
  `sigod openapi -server https://sigod.example.org` prints the document with sigod's public address.
  Set the authentication to an API key of type Bearer, with the reader's token. The confirmation is in
  the document, and sigod refuses it with that token.

An AI run by a provider sees what the tools return, including trainees' names and numbers. Before you
connect one, check that the entity's data protection rules allow that provider to see them.

### Imports: a preview, then a person

```sh
curl -H "Authorization: Bearer $SIGOD_TOKEN" -H 'Content-Type: application/json' \
  -d '{"rows":[{"code":"M01","area":"345","name":"Deveres","assessment":"QT","minutes":90,"active":true}]}' \
  http://127.0.0.1:8080/v1/imports/modules
```

If any row is wrong, the answer is `422` and lists each problem at `body.rows[i].field`, without the
value. Otherwise the answer is `201` with a preview: its id, the number of rows, the file's address and
SHA-256, and the address to confirm. A person looks at the file. To send it, they POST to the confirm
address with the approver's token:

```sh
curl -X POST -H "Authorization: Bearer $SIGOD_APPROVER_TOKEN" http://127.0.0.1:8080/v1/imports/<id>/confirm
```

sigod then opens the screen in SIGO, chooses the file in the import box and clicks Gravar, once, as a
person would. A second confirmation answers `409`. The preview then holds what SIGO said, and sigod
drops the file. Stopping sigod waits for an import that is being sent. Previews live in memory for 24
hours. A preview that says `failed` may still have reached SIGO, so look in SIGO before you prepare the
import again.

### The nightly check

`sigod check` signs in and reads every screen sigod uses. It also downloads the four import templates.
It reports any difference from what sigod expects, and exits 1 if it finds one. It reads only: about a
hundred page loads, in about 20 seconds. `sigod/deploy` has systemd user units that run it every night,
and a script that sends a failure to Pushover.

## How sigod keeps SIGO safe

- **It can click only a short, fixed list:**
  - sign in and sign out;
  - the menu entries for Módulos, Cursos, Ações de Formação, Formandos e Inscrições and Gestão de
    Inscrições;
  - Pesquisar or Filtrar, and the next page of a result;
  - the download of an import template;
  - Gravar in an import box.

  Every other request is refused before it leaves the process.
- **A click sends the form exactly as SIGO rendered it.** Only the search fields, and in an import the
  file field, may differ. A click follows SIGO's redirects only within SIGO. A redirect that sends the
  form on never comes back to an address the click went to, so the form is never sent twice.
- **The one change is the file a person confirmed.** The file leaves only with Gravar, and only if its
  bytes have the SHA-256 of the confirmed preview's file: the guard checks them as they leave. sigod
  counts an import as sent only when SIGO shows the import screen again. Otherwise the preview says
  `failed`, and a person looks in SIGO.
- **Logs and errors hold no secret or personal data.** A log line has the method, path, status and
  duration of each API call, never its query or body. An error names the field, never its value. Tests
  check both, over HTTP and over MCP.
- **Every safeguard has a test that fails without it.**

## Limits

- Enrolments and results cannot go through an import. A person types them in SIGO.
- sigod has not yet seen SIGO's answer to a real import. It reports SIGO's new message, any question,
  and any file SIGO sends back. Look in SIGO after the first import.
- Sign-in with Chave Móvel Digital needs the holder's phone, so sigod signs in with a username and
  password.

## Resumo em português

Ferramentas de código aberto, em Go, que dão ao SIGO a API que ele não tem.

- **A biblioteca** escreve os ficheiros Excel que o SIGO importa nos ecrãs Módulos, Cursos, Ações de
  Formação e Formandos e Inscrições. Valida antes cada linha contra as regras e as listas do próprio
  SIGO (NIF, Cartão de Cidadão, código postal, concelhos, países, áreas CNAEF) e não escreve nada se
  houver um erro. Diz todos os erros de uma vez. Não usa nada além da biblioteca padrão do Go e não
  contacta o SIGO.
- **O serviço `sigod`** entra no SIGO por uma entidade e oferece o seu trabalho como API HTTP. A API
  tem documento OpenAPI, para o Postman e para ações de GPT, e as mesmas operações existem como
  ferramentas MCP, para IAs, por HTTP ou stdio. Nenhuma IA confirma uma importação.
  As consultas respondem logo. Uma alteração devolve uma pré-visualização, e só segue quando uma pessoa
  a confirma, pela importação de Excel do próprio SIGO.
- **Proteções.** O `sigod` só carrega numa lista fixa de botões, envia cada formulário tal como o SIGO
  o mostrou, e não regista palavras-passe nem dados pessoais. Uma verificação noturna, só de leitura,
  avisa quando o SIGO muda.

Projeto independente, sem ligação ao operador do SIGO. Cada entidade usa a sua própria conta do SIGO.

## Licence

Apache License 2.0. See [LICENSE](LICENSE).
