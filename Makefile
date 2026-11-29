.PHONY: build test test-integration lint cover install clean

BIN := bin/screen-pilot
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o $(BIN) ./cmd/screen-pilot

test:
	go test -race -count=1 ./...

# Opens a disposable nested sway window on your desktop for ~10 s. Never touches your real windows.
test-integration:
	cd test && go test -tags integration -count=1 .

lint:
	gofmt -l . | (! grep .)
	go vet ./...
	golangci-lint run ./...
	! grep -rn --include='*.go' -E 'ydotool|/dev/uinput' cmd internal | grep -v 'internal/run/'

cover:
	go test -count=1 -coverpkg=./internal/... -coverprofile=unit.cov ./internal/...
	cd test && go test -tags integration -count=1 -coverpkg=../internal/... -coverprofile=../int.cov .
	awk 'FNR==1{next} {k=$$1" "$$2; if(!(k in c)||$$3>c[k])c[k]=$$3} END{print "mode: set"; for(k in c)print k, c[k]}' unit.cov int.cov > all.cov
	go tool cover -func=all.cov | tail -1

install: build
	scripts/install.sh $(BIN)

clean:
	rm -rf bin *.cov
