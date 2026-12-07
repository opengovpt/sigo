module github.com/septagon-oss/sigo/sigod

go 1.26.0

require (
	github.com/danielgtaylor/huma/v2 v2.40.0
	github.com/modelcontextprotocol/go-sdk v1.6.1
	github.com/septagon-oss/sigo v0.0.0
	golang.org/x/net v0.62.0
)

require (
	github.com/google/jsonschema-go v0.4.3 // indirect
	github.com/segmentio/asm v1.1.3 // indirect
	github.com/segmentio/encoding v0.5.4 // indirect
	github.com/yosida95/uritemplate/v3 v3.0.2 // indirect
	golang.org/x/oauth2 v0.35.0 // indirect
	golang.org/x/sys v0.49.0 // indirect
)

// Until the library is tagged; drop before the first sigod release.
replace github.com/septagon-oss/sigo => ../
