.PHONY: test gen demo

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
