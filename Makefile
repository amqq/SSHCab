# SSHCab build file. Needs GNU Make 4.0 or newer on Linux, macOS or Windows.
#
# On Windows, install GNU Make (for example `winget install ezwinports.make`,
# `choco install make` or `scoop install make`) and run `make` from
# PowerShell, cmd or Git Bash. Recipes then run in cmd.exe.
#
# Common targets:
#   make build                 panel + binary for this machine  -> bin/sshcab[.exe]
#   make build-all             panel + binaries for PLATFORMS    -> bin/dist/
#   make build-linux-arm64     panel + one binary for an OS/arch -> bin/dist/
#   make test | lint | run | clean | help

BINARY   := sshcab
PKG      := github.com/amqq/SSHCab
MAIN     := ./cmd/sshcab
BIN_DIR  := bin
DIST_DIR := $(BIN_DIR)/dist

# Targets for `make build-all`. Override on the command line, e.g.
#   make build-all PLATFORMS="linux/amd64 windows/amd64"
PLATFORMS ?= linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64

# ---- platform differences -------------------------------------------------

ifeq ($(OS),Windows_NT)
  # Use cmd.exe even when sh.exe (Git Bash) is on PATH, so recipes behave
  # the same everywhere on Windows.
  SHELL       := cmd.exe
  .SHELLFLAGS := /d /c
  NULL        := NUL
  Q           :=
  fixpath      = $(subst /,\,$(1))
  rmdir        = if exist "$(call fixpath,$(1))" rmdir /s /q "$(call fixpath,$(1))"
  rmfile       = if exist "$(call fixpath,$(1))" del /f /q "$(call fixpath,$(1))"
  # The race detector needs cgo and a C compiler (gcc), which Windows
  # machines rarely have. Enable it with `make test RACE=1`.
  RACE        ?= 0
else
  NULL        := /dev/null
  Q           := "
  fixpath      = $(1)
  rmdir        = rm -rf "$(1)"
  rmfile       = rm -f "$(1)"
  RACE        ?= 1
endif

# Executable suffix of the machine running make (".exe" on Windows).
HOST_EXE := $(strip $(shell go env GOEXE))

# ---- version information --------------------------------------------------

VERSION ?= $(strip $(shell git describe --tags --always --dirty 2>$(NULL) || echo dev))
COMMIT  ?= $(strip $(shell git rev-parse --short HEAD 2>$(NULL) || echo none))
LDFLAGS := -s -w -X $(PKG)/internal/version.Version=$(VERSION) -X $(PKG)/internal/version.Commit=$(COMMIT)
GOBUILD  = go build -trimpath -ldflags "$(LDFLAGS)"

# Static binaries without a C toolchain: required for cross-compiling.
export CGO_ENABLED := 0

.PHONY: all build build-all go web web-deps test lint check run clean help

all: build

## help: list the main targets
help:
	@echo Targets:
	@echo $(Q)  build             admin panel and binary for this machine: $(call fixpath,$(BIN_DIR)/$(BINARY)$(HOST_EXE))$(Q)
	@echo $(Q)  build-all         admin panel and binaries for: $(PLATFORMS)$(Q)
	@echo $(Q)  build-OS-ARCH     one platform, for example build-linux-arm64 or build-windows-amd64$(Q)
	@echo $(Q)  go                Go binary only, web/dist must already be built$(Q)
	@echo $(Q)  web               admin panel only, into web/dist$(Q)
	@echo $(Q)  test              Go tests, RACE=$(RACE)$(Q)
	@echo $(Q)  lint              golangci-lint and the frontend type check$(Q)
	@echo $(Q)  run               build, then start with config.yaml$(Q)
	@echo $(Q)  clean             remove build output$(Q)
	@echo $(Q)Cross builds go to $(call fixpath,$(DIST_DIR))/$(BINARY)_OS_ARCH, with .exe for Windows.$(Q)

# ---- admin panel ------------------------------------------------------------

# npm ci rewrites node_modules/.package-lock.json, so it reruns only when
# web/package-lock.json changes.
web/node_modules/.package-lock.json: web/package-lock.json
	cd web && npm ci

web-deps:
	cd web && npm ci

## web: build the admin panel into web/dist (embedded by go build)
web: web/node_modules/.package-lock.json
	cd web && npm run build

# ---- binaries ---------------------------------------------------------------

## build: build the admin panel and the binary for this machine
build: web
	@$(MAKE) --no-print-directory go

## go: build the Go binary for this machine (use build-OS-ARCH for other platforms)
go:
	$(GOBUILD) -o $(BIN_DIR)/$(BINARY)$(HOST_EXE) $(MAIN)

## build-all: build the admin panel once, then a binary for every platform in PLATFORMS
build-all: $(foreach p,$(PLATFORMS),build-$(subst /,-,$(p)))

# build-OS-ARCH, e.g. build-linux-arm64. Any pair from `go tool dist list`
# works. GOOS and GOARCH are exported only to this recipe.
build-%: export GOOS = $(word 1,$(subst -, ,$*))
build-%: export GOARCH = $(word 2,$(subst -, ,$*))
build-%: web
	$(GOBUILD) -o $(DIST_DIR)/$(BINARY)_$(GOOS)_$(GOARCH)$(if $(filter windows,$(GOOS)),.exe) $(MAIN)

# ---- checks -----------------------------------------------------------------

ifeq ($(RACE),1)
test: export CGO_ENABLED := 1
test: RACE_FLAG := -race
endif

## test: run the Go tests (with the race detector when RACE=1)
test:
	go test $(RACE_FLAG) -count=1 ./...

## lint: run golangci-lint and the frontend type check
lint:
	golangci-lint run ./...
	cd web && npm run check

check: lint test

# ---- running ----------------------------------------------------------------

## run: build and start SSHCab with ./config.yaml (copy docs/config.yaml first)
run: build
	$(call fixpath,$(BIN_DIR)/$(BINARY)$(HOST_EXE)) --config config.yaml

## clean: remove build output (keeps web/dist/.gitkeep)
clean:
	$(call rmdir,$(BIN_DIR))
	$(call rmdir,web/dist/assets)
	$(call rmfile,web/dist/index.html)
	$(call rmfile,web/dist/favicon.svg)
	$(call rmfile,web/dist/theme-init.js)
