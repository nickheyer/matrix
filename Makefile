.PHONY: test test-ext test-all verify-paint cover fuzz cross gen demo dev devtools

DEVTOOLS_SOCK ?= /tmp/matrix-devtools.sock
EXT_DIRS := ext/neo ext/syntax ext/ssh ext/web ext/router ext/dock
CORE_PKGS := ./anim ./devtools ./fiber ./keymap ./layout ./runtime ./style ./term ./testutil ./ui ./ui/editor ./vdom
# The root package's tests live in ./tests/matrix, so its coverage is measured through them.
ROOT_PKG := github.com/nickheyer/matrix

test:
	go vet ./...
	go test -race -count=1 ./...
	go test -bench='BenchmarkDiff(Incremental|Full)240x80' -benchmem -benchtime=250ms -run=^$$ ./term

test-ext:
	@for d in $(EXT_DIRS); do \
		echo "=== $$d ==="; \
		(cd "$$d" && go vet ./... && go build ./... && go test -race -count=1 ./...) || exit 1; \
	done

test-all: test test-ext

# Runs every test with MATRIX_PAINT=verify: each incrementally painted frame is compared with a
# paint from scratch of the same tree, and the first differing cell panics.
verify-paint:
	MATRIX_PAINT=verify go test -count=1 ./...
	@for d in $(EXT_DIRS); do \
		echo "=== $$d ==="; \
		(cd "$$d" && MATRIX_PAINT=verify go test -count=1 ./...) || exit 1; \
	done

cover:
	@echo "=== Core Coverage Gate (>= 85.0%) ==="
	@go test -count=1 -cover $(CORE_PKGS) | tee /tmp/matrix-core-cover.out
	@go test -count=1 -cover -coverpkg=$(ROOT_PKG) ./tests/matrix | tee -a /tmp/matrix-core-cover.out
	@awk '/^FAIL/ { printf("FAIL: tests failed: %s\n", $$0); fail=1 } /coverage:/ { pct=$$5; sub(/%/, "", pct); if (pct+0 < 85.0) { printf("FAIL: %s below 85%% (%.1f%%)\n", $$2, pct+0); fail=1 } } END { exit fail }' /tmp/matrix-core-cover.out
	@for d in $(EXT_DIRS); do \
		echo "=== $$d Coverage Gate (>= 85.0%) ==="; \
		(cd "$$d" && go test -count=1 -cover ./... | tee /tmp/matrix-ext-cover.out && \
		awk '/^FAIL/ { printf("FAIL: tests failed: %s\n", $$0); fail=1 } /coverage:/ { pct=$$5; sub(/%/, "", pct); if (pct+0 < 85.0) { printf("FAIL: %s below 85%% (%.1f%%)\n", $$2, pct+0); fail=1 } } END { exit fail }' /tmp/matrix-ext-cover.out) || exit 1; \
	done

fuzz:
	go test -run=^$$ -fuzz=FuzzColorParsingAndOps -fuzztime=2s ./style
	go test -run=^$$ -fuzz=FuzzInputParserFeed -fuzztime=2s ./term
	go test -run=^$$ -fuzz=FuzzInputParserAmbiguousPrefixes -fuzztime=2s ./term
	go test -run=^$$ -fuzz=FuzzParseOSC11Color -fuzztime=2s ./term
	go test -run=^$$ -fuzz=FuzzSixelAndKittyEncode -fuzztime=2s ./term
	go test -run=^$$ -fuzz=FuzzWrapTextTruncateAndDiff -fuzztime=2s ./term
	go test -run=^$$ -fuzz=FuzzFlexAndGridLayout -fuzztime=2s ./layout
	go test -run=^$$ -fuzz=FuzzKeyedReconciliation -fuzztime=2s ./fiber
	go test -run=^$$ -fuzz=FuzzIncrementalMatchesModel -fuzztime=2s ./fiber
	go test -run=^$$ -fuzz=FuzzSchedulingModel -fuzztime=2s ./fiber
	go test -run=^$$ -fuzz=FuzzParseSequenceAndMatcher -fuzztime=2s ./keymap
	go test -run=^$$ -fuzz=FuzzPieceTableOperations -fuzztime=2s ./ui/editor
	go test -run=^$$ -fuzz=FuzzDocumentEditsUndoAndSearch -fuzztime=2s ./ui/editor
	go test -run=^$$ -fuzz=FuzzMarkdownAndFuzzyScore -fuzztime=2s ./ui
	(cd ext/syntax && go test -run=^$$ -fuzz=FuzzParseQueryAndHighlight -fuzztime=2s ./...)
	(cd ext/ssh && go test -run=^$$ -fuzz=FuzzSSHParsers -fuzztime=2s ./...)
	(cd ext/router && go test -run=^$$ -fuzz=FuzzRouteMatcher -fuzztime=2s ./...)
	(cd ext/dock && go test -run=^$$ -fuzz=FuzzLayoutOpsAndJSON -fuzztime=2s ./...)

cross:
	@for os_arch in linux/amd64 darwin/arm64 windows/amd64; do \
		os=$${os_arch%/*}; arch=$${os_arch#*/}; \
		echo "=== Cross-build $$os/$$arch ==="; \
		GOOS=$$os GOARCH=$$arch go build ./... || exit 1; \
		for d in $(EXT_DIRS); do \
			(cd "$$d" && GOOS=$$os GOARCH=$$arch go build ./...) || exit 1; \
		done; \
	done
	GOOS=darwin GOARCH=arm64 go vet ./...
	GOOS=darwin GOARCH=arm64 go test -c -o /dev/null ./term

gen:
	# goldens
	MATRIX_UPDATE_SNAPSHOTS=1 go test -race -count=1 ./...
	# vhs tapes
	for f in docs/demos/*.tape; do vhs "$$f" || exit 1; done
	# poster frames: a README cannot embed a .webm, so it shows a frame that links to the video
	ffmpeg -v error -y -ss 4 -i docs/demos/demo.webm -frames:v 1 docs/demos/demo.png
	ffmpeg -v error -y -ss 6 -i docs/demos/dom.webm -frames:v 1 docs/demos/dom.png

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
