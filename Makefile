.PHONY: test tidy gen demo dev devtools

DEVTOOLS_SOCK ?= /tmp/matrix-devtools.sock

test:
	go test -race -v ./...
	cd ext/dock && go test -race -v ./...
	cd ext/neo && go test -race -v ./...
	cd ext/router && go test -race -v ./...
	cd ext/ssh && go test -race -v ./...
	cd ext/syntax && go test -race -v ./...
	cd ext/web && go test -race -v ./...

# ext modules require the core at a tagged version; until that tag is out, tidy them against this checkout
tidy:
	go mod tidy
	for m in dock neo router ssh syntax web; do \
		(cd ext/$$m && go mod edit -replace github.com/nickheyer/matrix=../.. && go mod tidy; s=$$?; \
		go mod edit -dropreplace github.com/nickheyer/matrix; exit $$s) || exit 1; \
	done

gen:
	# goldens
	MATRIX_UPDATE_SNAPSHOTS=1 go test -race -count=1 ./...
	# vhs tapes
	for f in docs/demos/*.tape; do vhs "$$f" || exit 1; done

dev:
	@rm -f "$(DEVTOOLS_SOCK)"
	MATRIX_DEVTOOLS_SOCK="$(DEVTOOLS_SOCK)" go run ./examples/all

devtools:
	go run ./cmd/matrix-devtools attach "$(DEVTOOLS_SOCK)"
