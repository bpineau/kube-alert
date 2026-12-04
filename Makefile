.DEFAULT_GOAL := build

ENVTEST := sigs.k8s.io/controller-runtime/tools/setup-envtest@v0.25.3
K8S_VERSION := 1.37.0
GOVULNCHECK := golang.org/x/vuln/cmd/govulncheck@v1.10.0

.PHONY: build install deps fmt check-fmt vet lint vuln test integration verify clean

build:
	CGO_ENABLED=0 go build -trimpath -o kube-alert .

install:
	CGO_ENABLED=0 go install -trimpath .

deps:
	go mod download

fmt:
	go fmt ./...

check-fmt:
	@files=$$(gofmt -l .) && { test -z "$$files" || { echo "$$files"; exit 1; }; }
	@find . -name '*.go' | while IFS= read -r f; do \
		expand -t 8 "$$f" | awk -v f="$$f" 'length > 100 { \
			print f ":" NR ": line exceeds 100 columns"; bad=1 } END { exit bad }' \
			|| exit 1; \
	done

vet:
	go vet ./...

lint:
	golangci-lint config verify
	golangci-lint run --max-issues-per-linter=0 --max-same-issues=0 ./...

vuln:
	go run $(GOVULNCHECK) ./...

test:
	go test -race -timeout 5m ./...

integration:
	@assets=$${KUBEBUILDER_ASSETS:-$$(go run $(ENVTEST) use -p path $(K8S_VERSION))} && \
		test -n "$$assets" && KUBEBUILDER_ASSETS="$$assets" \
		go test -count=1 -race -timeout 5m -coverpkg=./... -coverprofile=coverage.out ./...
	@go tool cover -func=coverage.out | \
		awk '/^total:/ {print; pass=$$NF+0 >= 90} END {exit !pass}'

verify: check-fmt vet lint vuln integration build
	go mod tidy -diff
	go mod verify

clean:
	rm -f kube-alert coverage.out
