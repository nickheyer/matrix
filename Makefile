.PHONY: test vet lint tidy demo dev devtools

DEVTOOLS_SOCK ?= /tmp/matrix-devtools.sock
DEMO ?=

# The core module, the modules that add a dependency of their own, and the examples.
MODULES := . ssh syntax web examples

test:
	for m in $(MODULES); do (cd $$m && MATRIX_PAINT=verify go test -race ./...) || exit 1; done

vet:
	for m in $(MODULES); do (cd $$m && go vet ./...) || exit 1; done

lint:
	for m in $(MODULES); do (cd $$m && golangci-lint run ./...) || exit 1; done

tidy:
	for m in $(MODULES); do (cd $$m && go mod tidy) || exit 1; done

demo:
	cd examples && go run . $(DEMO)

devtools:
	go run ./cmd/matrix-devtools attach "$(DEVTOOLS_SOCK)"

dev:
	@rm -f "$(DEVTOOLS_SOCK)"
	@if [ -n "$$TMUX" ]; then \
		PANE=$$(tmux split-window -v -l 35% -P -F '#{pane_id}' "go run ./cmd/matrix-devtools attach '$(DEVTOOLS_SOCK)'"); \
		MATRIX_DEVTOOLS_SOCK="$(DEVTOOLS_SOCK)" $(MAKE) demo DEMO="$(DEMO)"; \
		tmux kill-pane -t "$$PANE" 2>/dev/null || true; \
		rm -f "$(DEVTOOLS_SOCK)"; \
	elif command -v tmux >/dev/null 2>&1; then \
		SESS="matrix-dev-$$$$"; \
		tmux new-session -d -s "$$SESS" "MATRIX_DEVTOOLS_SOCK='$(DEVTOOLS_SOCK)' $(MAKE) demo DEMO='$(DEMO)'; tmux kill-session -t '$$SESS' 2>/dev/null || true" \; \
		split-window -v -l 35% -t "$$SESS" "go run ./cmd/matrix-devtools attach '$(DEVTOOLS_SOCK)'" \; \
		select-pane -t "$$SESS:0.0" \; \
		set-option -t "$$SESS" mouse on \; \
		attach-session -t "$$SESS"; \
		rm -f "$(DEVTOOLS_SOCK)"; \
	else \
		echo "tmux not found; running demo with MATRIX_DEVTOOLS_SOCK=$(DEVTOOLS_SOCK)"; \
		echo "Attach from another terminal with: make devtools"; \
		MATRIX_DEVTOOLS_SOCK="$(DEVTOOLS_SOCK)" $(MAKE) demo DEMO="$(DEMO)"; \
		rm -f "$(DEVTOOLS_SOCK)"; \
	fi
