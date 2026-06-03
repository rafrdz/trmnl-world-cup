BINARY_NAME=trmnl-wc-server

.PHONY: build run test clean

build:
	go build -o $(BINARY_NAME) main.go

run:
	go run main.go

test:
	go test -v ./...

clean:
	rm -f $(BINARY_NAME)
