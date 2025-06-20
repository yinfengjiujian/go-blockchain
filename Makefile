# 可选增强版
build:
	mkdir -p bin
	go build -o ./bin/blockChain

run: build
	./bin/blockChain

test:
	go test ./... -v -cover
