.PHONY: test test-update bench demo

test:
	go test -race -count=1 -v ./...

test-update:
	MATRIX_UPDATE_SNAPSHOTS=1 go test -race -count=1 ./...

bench:
	go test -bench=. -benchmem -benchtime=250ms -run=^$ ./...

demo:
	go run ./cmd/showcase
