.PHONY: test vet lint check tidy demo dev

DEVTOOLS_SOCK ?= /tmp/matrix-devtools.sock
DEMO ?=

test:
	MATRIX_PAINT=verify go test -race ./...

vet:
	go vet ./...

lint:
	golangci-lint run ./...
	golangci-lint run --build-tags=devtools ./...

check: vet lint test

tidy:
	go mod tidy

demo:
	go run ./examples $(DEMO)

dev:
	@rm -f "$(DEVTOOLS_SOCK)"
	@if [ -n "$$TMUX" ]; then \
		PANE=$$(tmux split-window -v -l 35% -P -F '#{pane_id}' "MATRIX_DEVTOOLS_ATTACH='$(DEVTOOLS_SOCK)' go run -tags devtools ./examples"); \
		MATRIX_DEVTOOLS_SOCK="$(DEVTOOLS_SOCK)" go run -tags devtools ./examples $(DEMO); \
		tmux kill-pane -t "$$PANE" 2>/dev/null || true; \
		rm -f "$(DEVTOOLS_SOCK)"; \
	elif command -v tmux >/dev/null 2>&1; then \
		SESS="matrix-dev-$$$$"; \
		tmux new-session -d -s "$$SESS" "MATRIX_DEVTOOLS_SOCK='$(DEVTOOLS_SOCK)' go run -tags devtools ./examples $(DEMO); tmux kill-session -t '$$SESS' 2>/dev/null || true" \; \
		split-window -v -l 35% -t "$$SESS" "MATRIX_DEVTOOLS_ATTACH='$(DEVTOOLS_SOCK)' go run -tags devtools ./examples" \; \
		select-pane -t "$$SESS:0.0" \; \
		set-option -t "$$SESS" mouse on \; \
		attach-session -t "$$SESS"; \
		rm -f "$(DEVTOOLS_SOCK)"; \
	else \
		echo "tmux not found; running demo with MATRIX_DEVTOOLS_SOCK=$(DEVTOOLS_SOCK)"; \
		echo "Attach from another terminal with: MATRIX_DEVTOOLS_ATTACH=$(DEVTOOLS_SOCK) go run -tags devtools ./examples"; \
		MATRIX_DEVTOOLS_SOCK="$(DEVTOOLS_SOCK)" go run -tags devtools ./examples $(DEMO); \
		rm -f "$(DEVTOOLS_SOCK)"; \
	fi
