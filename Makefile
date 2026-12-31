.PHONY: build test acceptance lint docs

TOOL := go tool -modfile=tools/go.mod

build:
	go build ./...

test:
	go test ./...

# Needs Docker, OpenSSL, Perl and jq. The control plane keeps running afterwards.
acceptance:
	eval "$$(test/control-plane/up.sh)" && go test ./internal/provider -run '^TestAcc' -v -timeout 15m

lint:
	test -z "$$(gofmt -l .)"
	go vet ./...
	$(TOOL) staticcheck ./...
	terraform fmt -check -recursive examples test
	test/examples.sh

# Writes docs/ from the schemas, templates/ and examples/.
docs:
	$(TOOL) tfplugindocs generate --provider-name strato --rendered-provider-name Strato
