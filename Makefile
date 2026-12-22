APP := build/bin/Termide.app/Contents
ICONS := build/bin/icon.iconset

# Built with the Go version of the project, which it cannot check otherwise.
LINT := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0

.PHONY: build run install test lint

build: build/bin/icon.icns
	mkdir -p $(APP)/MacOS $(APP)/Resources
	go build -trimpath -ldflags "-s -w" -o $(APP)/MacOS/termide .
	cp build/darwin/Info.plist $(APP)/Info.plist
	cp build/bin/icon.icns $(APP)/Resources/icon.icns
	codesign --force --sign - build/bin/Termide.app

build/bin/icon.icns: build/appicon.png
	mkdir -p $(ICONS)
	sips -z 32 32 $< --out $(ICONS)/icon_16x16@2x.png
	sips -z 128 128 $< --out $(ICONS)/icon_128x128.png
	sips -z 256 256 $< --out $(ICONS)/icon_128x128@2x.png
	sips -z 512 512 $< --out $(ICONS)/icon_256x256@2x.png
	sips -z 1024 1024 $< --out $(ICONS)/icon_512x512@2x.png
	iconutil -c icns $(ICONS) -o $@

run: build
	open build/bin/Termide.app

install: build
	ditto build/bin/Termide.app /Applications/Termide.app

test:
	go test -race ./...

lint:
	$(LINT) fmt ./...
	$(LINT) run ./...
