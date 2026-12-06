.PHONY: test bench demo

test:
	go test -race -count=1 -v ./...

bench:
	go test -bench=. -benchmem -benchtime=250ms -run=^$ ./...

demo:
	go run ./cmd/showcase
