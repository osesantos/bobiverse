BIN ?= $(HOME)/.local/bin
APPS ?= $(HOME)/.local/share/applications
ICONS ?= $(HOME)/.local/share/icons/hicolor/256x256/apps

.PHONY: run build test lint icon install uninstall

run:
	go run ./cmd/bobctl

build:
	go build -o bin/bobctl ./cmd/bobctl

test:
	go test -race ./...

lint:
	go vet ./...
	test -z "$$(gofmt -l .)"

icon:
	rsvg-convert -w 256 -h 256 assets/bobiverse.svg -o assets/bobiverse.png

install:
	mkdir -p $(BIN) $(APPS) $(ICONS)
	go build -o $(BIN)/bobctl ./cmd/bobctl
	install -m 644 assets/bobiverse.png $(ICONS)/bobiverse.png
	sed 's#@BIN@#$(BIN)#' assets/bobiverse.desktop > $(APPS)/Bobiverse.desktop
	-update-desktop-database -q $(APPS) 2>/dev/null

uninstall:
	rm -f $(BIN)/bobctl $(ICONS)/bobiverse.png $(APPS)/Bobiverse.desktop
	-update-desktop-database -q $(APPS) 2>/dev/null
