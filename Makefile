# Go parameters
.PHONY: build test clean run build-race build-linux build-osx build-windows build-webui test-race enable-race

all: clean setup build-linux build-osx build-windows

BUILD_ENV=CGO_ENABLED=0
BUILD=`date +%FT%T%z`
LDFLAGS=-ldflags "-w -s -X main.Version=${VERSION} -X main.Build=${BUILD}"
# gin 只用 JSON 渲染，排除 msgpack 支持可少链入巨大的 ugorji/go/codec（二进制约小 5.6MB）
GOTAGS=-tags nomsgpack

GOCMD=go
GOBUILD=$(GOCMD) build
GOCLEAN=$(GOCMD) clean
GOTEST=$(GOCMD) test
GOGET=$(GOCMD) get
TARGET_EXEC=dedao-dl
WEBUI_DIR=webui

setup:
	mkdir -p Releases

build-webui:
	cd $(WEBUI_DIR) && npm ci && npm run build

build-linux: setup build-webui
	$(BUILD_ENV) GOARCH=amd64 GOOS=linux $(GOBUILD) $(GOTAGS) $(LDFLAGS) -o Releases/$(TARGET_EXEC)-linux-amd64

build-osx: setup build-webui
	$(BUILD_ENV) GOARCH=amd64 GOOS=darwin $(GOBUILD) $(GOTAGS) $(LDFLAGS) -o Releases/$(TARGET_EXEC)-darwin-amd64

build-windows: setup build-webui
	$(BUILD_ENV) GOARCH=amd64 GOOS=windows $(GOBUILD) $(GOTAGS) $(LDFLAGS) -o Releases/$(TARGET_EXEC)-windows-amd64.exe

default: all

build: build-webui
	$(BUILD_ENV) $(GOBUILD) $(RACE) $(GOTAGS) $(LDFLAGS) -o $(TARGET_EXEC) -v .

test:
	$(GOTEST) $(RACE) -v ./...

enable-race:
	$(eval RACE = -race)

build-race: enable-race build
test-race: enable-race test

run:
	$(GOBUILD) $(RACE) $(GOTAGS) -o $(TARGET_EXEC) -v .
	 ./$(TARGET_EXEC)

clean:
	$(GOCLEAN)
	rm -rf Releases


