module github.com/skosovsky/prompty/examples/host_dispatch

go 1.27.5

require (
	github.com/openai/openai-go/v4 v4.14.0
	github.com/skosovsky/contexty v0.13.4
	github.com/skosovsky/contexty/integration/chat v0.13.4
	github.com/skosovsky/prompty v0.17.3
	github.com/skosovsky/prompty/adapter/openai v0.17.3
	github.com/skosovsky/prompty/integration/toolsy v0.0.0
	github.com/skosovsky/routery v0.7.3
	github.com/skosovsky/toolsy v0.21.0
	github.com/stretchr/testify v1.12.1
)

require (
	github.com/coder/websocket v1.8.17 // indirect
	github.com/gabriel-vasile/mimetype v1.4.17 // indirect
	github.com/go-playground/locales v0.14.2 // indirect
	github.com/go-playground/universal-translator v0.18.2 // indirect
	github.com/go-playground/validator/v10 v10.30.6 // indirect
	github.com/google/jsonschema-go v0.4.4 // indirect
	github.com/leodido/go-urn v1.5.0 // indirect
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3 // indirect
	github.com/tidwall/gjson v1.21.3 // indirect
	github.com/tidwall/match v1.2.0 // indirect
	github.com/tidwall/pretty v1.3.1 // indirect
	github.com/tidwall/sjson v1.2.12 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/crypto v0.62.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
	golang.org/x/text v0.45.0 // indirect
)

replace github.com/skosovsky/prompty/adapter/openai => ../../adapter/openai

replace github.com/skosovsky/prompty => ../..

replace github.com/skosovsky/prompty/integration/toolsy => ../../integration/toolsy
