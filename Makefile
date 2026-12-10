.PHONY: test vet tidy devtools

DEVTOOLS_SOCK ?= /tmp/matrix-devtools.sock
EXT := dock neo router ssh syntax web

test:
	MATRIX_PAINT=verify go test -race ./...
	for m in $(EXT); do (cd ext/$$m && MATRIX_PAINT=verify go test -race ./...) || exit 1; done
	cd examples && MATRIX_PAINT=verify go test -race ./...

vet:
	go vet ./...
	for m in $(EXT); do (cd ext/$$m && go vet ./...) || exit 1; done
	cd examples && go vet ./...

tidy:
	go mod tidy
	for m in $(EXT); do \
		(cd ext/$$m && go mod edit -replace github.com/nickheyer/matrix=../.. && go mod tidy; s=$$?; \
		go mod edit -dropreplace github.com/nickheyer/matrix; exit $$s) || exit 1; \
	done
	cd examples && go mod tidy

devtools:
	go run ./cmd/matrix-devtools attach "$(DEVTOOLS_SOCK)"
