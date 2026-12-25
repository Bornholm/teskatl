.PHONY: all build relay dist packages test-release test-release-apk test-packages test test-race lint neutral adapter-pi adapter-pi-deps adapter-claude-code aar aar-check install install-service install-relay uninstall uninstall-relay

all: lint test

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

build: relay
	go build -trimpath -ldflags "-X main.version=$(VERSION)" -o build/bin/teskatl ./cmd/teskatl

# Relais Circuit v2 et rendez-vous publics, à déployer sur un serveur
# joignable depuis Internet.
relay:
	go build -trimpath -ldflags "-X main.version=$(VERSION)" -o build/bin/teskatl-relay ./cmd/teskatl-relay

# Archives de release dans dist/ : binaires statiques des plateformes
# publiées, extension Pi et mod Claude Code (voir scripts/dist.sh et docs/releasing.md).
# VERSION est obligatoire ici : la valeur par défaut (git describe) n'est pas
# un tag de release.
dist:
ifeq ($(origin VERSION),file)
	@echo "make dist VERSION=vX.Y.Z (ou vX.Y.Z-rc.N) : la version est obligatoire" >&2; exit 1
else
	sh scripts/dist.sh '$(VERSION)'
endif

# Archives, puis paquets Debian et pacman, dans dist/ (scripts/packages.sh).
packages: dist
	sh scripts/packages.sh '$(VERSION)'

# Tests des scripts de release : versions tirées des tags et push vers un
# faux dépôt AUR (rapides), puis
# signature de l'APK release avec un keystore jetable (SDK Android, JDK et
# archive android/app/libs/teskatl.aar requis).
test-release:
	bash scripts/test-release-version.sh
	bash scripts/test-aur-push.sh

test-release-apk:
	bash scripts/test-release-apk.sh

# Paquets et PKGBUILD, essayés dans des conteneurs Debian et Arch (docker).
test-packages:
	bash scripts/test-packages.sh

# Installation pour l'utilisateur courant, sans droits d'administration :
# binaire dans $(PREFIX)/bin (~/.local/bin par défaut), unité systemd
# utilisateur dans $(SYSTEMD_USER_DIR). DESTDIR préfixe les deux
# (empaquetage, essais).
PREFIX ?= $(HOME)/.local
BINDIR ?= $(PREFIX)/bin
SYSTEMD_USER_DIR ?= $(HOME)/.config/systemd/user

install: build
	install -Dm755 build/bin/teskatl $(DESTDIR)$(BINDIR)/teskatl
	@echo "teskatl installé dans $(DESTDIR)$(BINDIR) ; service : make install-service"

# L'unité désigne le binaire installé : son chemin y est écrit si BINDIR
# n'est pas ~/.local/bin.
install-service:
	install -d $(DESTDIR)$(SYSTEMD_USER_DIR)
	sed 's|%h/.local/bin/teskatl|$(BINDIR)/teskatl|' deploy/systemd/teskatl.service > $(DESTDIR)$(SYSTEMD_USER_DIR)/teskatl.service
	chmod 644 $(DESTDIR)$(SYSTEMD_USER_DIR)/teskatl.service
	@echo "unité écrite : $(DESTDIR)$(SYSTEMD_USER_DIR)/teskatl.service"
	@echo "puis : systemctl --user daemon-reload && systemctl --user enable --now teskatl"

# Relais, service système d'un serveur : binaire dans $(RELAY_BINDIR)
# (/usr/local/bin par défaut), unité dans $(SYSTEMD_SYSTEM_DIR), avec le
# chemin du binaire réécrit dans ExecStart. Droits d'administration requis
# sans DESTDIR.
RELAY_BINDIR ?= /usr/local/bin
SYSTEMD_SYSTEM_DIR ?= /etc/systemd/system

install-relay: relay
	install -Dm755 build/bin/teskatl-relay $(DESTDIR)$(RELAY_BINDIR)/teskatl-relay
	install -d $(DESTDIR)$(SYSTEMD_SYSTEM_DIR)
	sed 's|/usr/local/bin/teskatl-relay|$(RELAY_BINDIR)/teskatl-relay|' deploy/systemd/teskatl-relay.service > $(DESTDIR)$(SYSTEMD_SYSTEM_DIR)/teskatl-relay.service
	chmod 644 $(DESTDIR)$(SYSTEMD_SYSTEM_DIR)/teskatl-relay.service
	@echo "teskatl-relay installé dans $(DESTDIR)$(RELAY_BINDIR), unité : $(DESTDIR)$(SYSTEMD_SYSTEM_DIR)/teskatl-relay.service"
	@echo "puis : systemctl daemon-reload && systemctl enable --now teskatl-relay"

uninstall-relay:
	rm -f $(DESTDIR)$(RELAY_BINDIR)/teskatl-relay $(DESTDIR)$(SYSTEMD_SYSTEM_DIR)/teskatl-relay.service

uninstall:
	rm -f $(DESTDIR)$(BINDIR)/teskatl $(DESTDIR)$(SYSTEMD_USER_DIR)/teskatl.service

test:
	go test ./...

test-race:
	go test -race ./...

# Sources Go du module ; les répertoires cachés (copies de travail d'autres
# branches) n'en font pas partie.
GO_DIRS := cmd internal proto adapters

lint: neutral
	@test -z "$$(gofmt -l $(GO_DIRS))" || (gofmt -l $(GO_DIRS) && echo "fichiers à formater avec gofmt" && exit 1)
	go vet ./...

# Le démon, le contrat, le CLI et la façade mobile ne connaissent aucun agent (PF-09) : aucun
# nom d'agent ni de mécanisme propre à un agent dans leur code.
NEUTRAL_DIRS := cmd internal proto mobile
NEUTRAL_PATTERN := (?i:claude|anthropic)|(?<![\p{L}\w])[Pp]i(?![\p{L}\w])|pi-coding-agent|earendil|sendUserMessage|deliverAs|agent_settled|agent_end|session_shutdown|session_start|message_update|tool_execution

neutral:
	@if LC_ALL=C.UTF-8 grep -rnIP '$(NEUTRAL_PATTERN)' $(NEUTRAL_DIRS); then \
		echo "référence à un agent particulier hors de adapters/" ; exit 1 ; \
	fi

# Extension Pi : dépendances de développement, vérification des types, tests.
ADAPTER_PI := adapters/pi

adapter-pi-deps:
	cd $(ADAPTER_PI) && npm ci --ignore-scripts --no-audit --no-fund

adapter-pi: adapter-pi-deps
	cd $(ADAPTER_PI) && npx tsc --noEmit -p .
	cd $(ADAPTER_PI) && node --test --test-timeout=20000 'test/*.test.ts'

# Mod Claude Code : types et tests de sa partie qui ne dépend pas de Claude
# Code. Les essais dans un vrai Claude Code demandent
# TESKATL_CLAUDE_CONFORMANCE=1 (voir docs/development.md).
ADAPTER_CLAUDE_CODE := adapters/claude-code

adapter-claude-code:
	cd $(ADAPTER_CLAUDE_CODE) && npm ci --ignore-scripts --no-audit --no-fund
	cd $(ADAPTER_CLAUDE_CODE) && npx tsc --noEmit -p .
	cd $(ADAPTER_CLAUDE_CODE) && node --test --test-timeout=20000 'test/*.test.ts'

# Android : archive de la façade mobile (mobile/), pour l'application.
# gomobile et gobind sont construits dans build/bin (ignoré par git), aux
# versions fixées par go.mod (directive tool) ; rien n'est installé
# globalement.
ANDROID_HOME ?= $(HOME)/Android/Sdk
ANDROID_NDK_HOME ?= $(ANDROID_HOME)/ndk/27.2.12479018
export ANDROID_HOME ANDROID_NDK_HOME

# -checklinkname=0 : github.com/wlynxg/anet (interfaces réseau sous Android)
# utilise go:linkname vers net.zoneCache, refusé par défaut depuis Go 1.23.
# max-page-size : Android 15+ exige des segments alignés sur 16 Kio.
MOBILE_LDFLAGS := -s -w -checklinkname=0 '-extldflags=-Wl,-z,max-page-size=16384'
AAR := build/android/teskatl.aar

build/bin/gomobile build/bin/gobind: go.mod go.sum
	go build -o build/bin/ golang.org/x/mobile/cmd/gomobile golang.org/x/mobile/cmd/gobind

aar: build/bin/gomobile build/bin/gobind
	mkdir -p $(dir $(AAR))
	PATH=$(CURDIR)/build/bin:$$PATH gomobile bind -target=android/arm64,android/amd64 -androidapi 26 -javapkg org.teskatl.core -trimpath -ldflags="$(MOBILE_LDFLAGS)" -o $(AAR) ./mobile
	@$(MAKE) --no-print-directory aar-check
	@ls -l $(AAR)

# Vérifie l'archive : classes Java attendues, bibliothèques des deux ABI
# alignées sur 16 Kio.
aar-check:
	sh mobile/check-aar.sh $(AAR)
