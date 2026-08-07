.PHONY: all build frontend backend run test lint docker clean

BINARY := bin/mangarium
IMAGE  := coolknight/mangarium

all: build

# The Go binary embeds web/dist via go:embed (see web/embed.go), so the
# frontend must be built first any time it changed.
frontend:
	cd web && npm install && npm run build

backend:
	go build -trimpath -o $(BINARY) ./cmd/mangarium

build: frontend backend

run: build
	MANGARIUM_LIBRARY_ROOT=$${MANGARIUM_LIBRARY_ROOT:-./testdata/library} \
	MANGARIUM_DATA_DIR=$${MANGARIUM_DATA_DIR:-./testdata/data} \
	./$(BINARY)

test:
	go vet ./...
	go test ./...
	cd web && npm run lint

docker:
	docker build -t $(IMAGE):latest .

clean:
	rm -rf bin web/dist
