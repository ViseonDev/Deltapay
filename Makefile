.PHONY: test race vet

test:
	go test ./...

race:
	go test -race -count=1 ./...

vet:
	go vet ./...
