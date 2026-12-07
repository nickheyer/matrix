.PHONY: test gen demo dev devtools

DEVTOOLS_SOCK ?= /tmp/matrix-devtools.sock

test:
	go test -race -count=1 -v ./...
	go test -bench=. -benchmem -benchtime=250ms -run=^$ ./...

gen:
	# goldens
	MATRIX_UPDATE_SNAPSHOTS=1 go test -race -count=1 ./...
	# vhs tapes
	for f in docs/demos/*.tape; do vhs "$$f" || exit 1; done

demo:
	go run ./examples/all

devtools:
	go run ./cmd/matrix-devtools attach "$(DEVTOOLS_SOCK)"

dev:
	@rm -f "$(DEVTOOLS_SOCK)"
	@if [ -n "$$TMUX" ]; then \
		PANE=$$(tmux split-window -v -l 35% -P -F '#{pane_id}' "go run ./cmd/matrix-devtools attach '$(DEVTOOLS_SOCK)'"); \
		MATRIX_DEVTOOLS_SOCK="$(DEVTOOLS_SOCK)" $(MAKE) demo; \
		tmux kill-pane -t "$$PANE" 2>/dev/null || true; \
		rm -f "$(DEVTOOLS_SOCK)"; \
	elif command -v tmux >/dev/null 2>&1; then \
		SESS="matrix-dev-$$$$"; \
		tmux new-session -d -s "$$SESS" "MATRIX_DEVTOOLS_SOCK='$(DEVTOOLS_SOCK)' $(MAKE) demo; tmux kill-session -t '$$SESS' 2>/dev/null || true" \; \
		split-window -v -l 35% -t "$$SESS" "go run ./cmd/matrix-devtools attach '$(DEVTOOLS_SOCK)'" \; \
		select-pane -t "$$SESS:0.0" \; \
		set-option -t "$$SESS" mouse on \; \
		attach-session -t "$$SESS"; \
		rm -f "$(DEVTOOLS_SOCK)"; \
	else \
		echo "tmux not found; running demo with MATRIX_DEVTOOLS_SOCK=$(DEVTOOLS_SOCK)"; \
		echo "Attach from another terminal with: make devtools"; \
		MATRIX_DEVTOOLS_SOCK="$(DEVTOOLS_SOCK)" $(MAKE) demo; \
		rm -f "$(DEVTOOLS_SOCK)"; \
	fi
