# Tools are pinned here and run through `go run`, so nothing needs installing
# and local runs match CI.
GOLANGCI_LINT := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0
GOVULNCHECK   := go run golang.org/x/vuln/cmd/govulncheck@v1.11.0
GITLEAKS      := go run github.com/zricethezav/gitleaks/v8@v8.30.1

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: all build test lint fmt audit vuln secrets hooks clean

all: lint test build

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/meshalerts ./cmd/meshalerts

test:
	go test -race -count=1 ./...

# Formatting, vet, staticcheck, gosec and the rest; see .golangci.yml.
lint:
	$(GOLANGCI_LINT) run ./...

fmt:
	$(GOLANGCI_LINT) fmt ./...

# Security audit: known vulnerabilities, leaked secrets, module integrity.
# Code-level security checks (gosec) run as part of `make lint`.
audit: vuln secrets
	go mod verify

vuln:
	$(GOVULNCHECK) ./...

secrets:
	$(GITLEAKS) dir --no-banner .

# Install the pre-commit hook.
hooks:
	git config core.hooksPath .githooks

clean:
	rm -rf bin

# Regenerate internal/mesh/meshpb from the vendored Meshtastic definitions.
# Needs protoc on the PATH; the generated code is committed, so CI does not.
PROTO_DIR := third_party/meshtastic
PROTO_OUT := internal/mesh/meshpb
PROTO_SRC := $(wildcard $(PROTO_DIR)/meshtastic/*.proto)
PROTO_MAP := $(foreach f,$(PROTO_SRC),--go_opt=M$(patsubst $(PROTO_DIR)/%,%,$(f))=github.com/868-no/MeshAlerts/$(PROTO_OUT)\;meshpb)

.PHONY: proto
proto:
	GOBIN=$(CURDIR)/bin/tools go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12
	rm -f $(PROTO_OUT)/*.pb.go
	PATH="$(CURDIR)/bin/tools:$$PATH" protoc -I $(PROTO_DIR) \
		--go_out=. --go_opt=module=github.com/868-no/MeshAlerts $(PROTO_MAP) \
		$(patsubst $(PROTO_DIR)/%,%,$(PROTO_SRC))

# Container image. hadolint and trivy run from their own images, so only
# Docker is needed.
IMAGE ?= meshalerts

.PHONY: image image-lint image-scan
image: image-lint
	docker build --build-arg VERSION=$(VERSION) -t $(IMAGE) .
	$(MAKE) image-scan

image-lint:
	docker run --rm -i hadolint/hadolint < Dockerfile

image-scan:
	docker run --rm -v /var/run/docker.sock:/var/run/docker.sock aquasec/trivy:latest --quiet \
		image --exit-code 1 --severity HIGH,CRITICAL --ignore-unfixed $(IMAGE)
