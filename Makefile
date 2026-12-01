# Adapter modules are tested separately: ./... stops at nested go.mod files.
ADAPTERS := $(wildcard adapters/*)

.PHONY: test race vet lint

test:
	go test ./...
	@for m in $(ADAPTERS); do (cd $$m && go test ./...) || exit 1; done

race:
	go test -race -count=1 ./...
	@for m in $(ADAPTERS); do (cd $$m && go test -race -count=1 ./...) || exit 1; done

vet:
	go vet ./...
	@for m in $(ADAPTERS); do (cd $$m && go vet ./...) || exit 1; done

lint:
	golangci-lint run
	@for m in $(ADAPTERS); do (cd $$m && golangci-lint run --config ../../.golangci.yml) || exit 1; done

FUZZTIME ?= 30s

.PHONY: fuzz
fuzz:
	go test ./money -run='^$$' -fuzz=FuzzAllocateSumsToTotal -fuzztime=$(FUZZTIME)
	go test ./money -run='^$$' -fuzz=FuzzSplitIsFair -fuzztime=$(FUZZTIME)
	go test ./money -run='^$$' -fuzz=FuzzParseRoundTrip -fuzztime=$(FUZZTIME)
	go test ./webhooks -run='^$$' -fuzz=FuzzParse -fuzztime=$(FUZZTIME)
	go test ./recon -run='^$$' -fuzz=FuzzParseCSV -fuzztime=$(FUZZTIME)
	go test ./security/envelope -run='^$$' -fuzz=FuzzOpen -fuzztime=$(FUZZTIME)
