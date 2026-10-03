.PHONY: test race vet

test:
	go test ./...

race:
	go test -race -count=1 ./...

vet:
	go vet ./...

FUZZTIME ?= 30s

.PHONY: fuzz
fuzz:
	go test ./money -run='^$$' -fuzz=FuzzAllocateSumsToTotal -fuzztime=$(FUZZTIME)
	go test ./money -run='^$$' -fuzz=FuzzSplitIsFair -fuzztime=$(FUZZTIME)
	go test ./money -run='^$$' -fuzz=FuzzParseRoundTrip -fuzztime=$(FUZZTIME)
	go test ./webhooks -run='^$$' -fuzz=FuzzParse -fuzztime=$(FUZZTIME)

.PHONY: lint
lint:
	golangci-lint run
