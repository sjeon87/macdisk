BINARY := macdisk
BIN_DIR := bin

.PHONY: build test vet install clean

build:
	@mkdir -p $(BIN_DIR)
	go build -o $(BIN_DIR)/$(BINARY) ./cmd/macdisk

test:
	go test -race -v ./...

vet:
	go vet ./...

install:
	go install ./cmd/macdisk

clean:
	rm -rf $(BIN_DIR)
