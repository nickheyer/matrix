.PHONY: test vet lint fuzz examples check tidy

test:
	go test -race -count=1 ./...

vet:
	go vet ./...

lint:
	golangci-lint run ./...
	cd examples && golangci-lint run --config ../.golangci.yml ./...

FUZZTIME ?= 5s

fuzz:
	@for target in $$(grep -ho '^func Fuzz[A-Za-z0-9_]*' tests/unit/*_test.go | cut -d' ' -f2); do \
		echo "fuzzing $$target for $(FUZZTIME)"; \
		go test -run '^$$' -fuzz "^$$target\$$" -fuzztime $(FUZZTIME) ./tests/unit || exit 1; \
	done

examples:
	cd examples && go vet ./... && go build ./...

check: vet lint test examples

tidy:
	go mod tidy
	cd examples && go mod tidy
