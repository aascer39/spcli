.PHONY: build test vet fmt clean

build:
	go build -o bin/scoop-sp.exe ./cmd/scoop-sp

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

clean:
	rm -rf bin
