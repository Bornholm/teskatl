.PHONY: all build test test-race lint neutral adapter-pi adapter-pi-deps

all: lint test

build:
	go build -o build/bin/teskatl ./cmd/teskatl

test:
	go test ./...

test-race:
	go test -race ./...

# Sources Go du module ; .claude/ et les autres répertoires cachés (copies
# de travail d'autres branches) n'en font pas partie.
GO_DIRS := cmd internal proto adapters

lint: neutral
	@test -z "$$(gofmt -l $(GO_DIRS))" || (gofmt -l $(GO_DIRS) && echo "fichiers à formater avec gofmt" && exit 1)
	go vet ./...

# Le démon, le contrat et le CLI ne connaissent aucun agent (PF-09) : aucun
# nom d'agent ni de mécanisme propre à un agent dans leur code.
NEUTRAL_DIRS := cmd internal proto
NEUTRAL_PATTERN := \b[Pp]i\b|pi-coding-agent|earendil|sendUserMessage|deliverAs|agent_settled|agent_end|session_shutdown|session_start|message_update|tool_execution

neutral:
	@if grep -rnIP '$(NEUTRAL_PATTERN)' $(NEUTRAL_DIRS); then \
		echo "référence à un agent particulier hors de adapters/" ; exit 1 ; \
	fi

# Extension Pi : dépendances de développement, vérification des types, tests.
ADAPTER_PI := adapters/pi

adapter-pi-deps:
	cd $(ADAPTER_PI) && npm ci --ignore-scripts --no-audit --no-fund

adapter-pi: adapter-pi-deps
	cd $(ADAPTER_PI) && npx tsc --noEmit -p .
	cd $(ADAPTER_PI) && node --test --test-timeout=20000 'test/*.test.ts'
