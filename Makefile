# 可选增强版
build:
	mkdir -p bin
	go build -o ./bin/duanBlock

run: build
	./bin/duanBlock

test:
	go test ./... -v -cover
