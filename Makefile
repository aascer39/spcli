.PHONY: build test vet fmt clean

build:
	go build -o bin/spcli.exe ./cmd/spcli

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

clean:
	rm -rf bin
