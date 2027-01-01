BIN      ?= srtspec
PREFIX   ?= $(HOME)/code/bin
DEST     := $(PREFIX)/$(BIN)

include buildinfo.mk

# Shell tests for the recipe helpers.
RECIPE_TESTS := $(wildcard recipes/*/*-test.sh)

.PHONY: build install resign clean test test-recipes tidy fmt lint llms check

build:
	go build -ldflags "$(BUILDINFO_LDFLAGS)" -o $(BIN) ./cmd/srtspec

install: build
	mkdir -p $(PREFIX)
	cp $(BIN) $(DEST)
	$(MAKE) resign BIN=$(DEST)

# Strip com.apple.provenance xattr and re-apply adhoc signature.
# macOS 15+ taskgated kills adhoc-signed binaries whose provenance xattr
# no longer matches the on-disk signature.
resign:
	@if [ "$$(uname)" = "Darwin" ]; then \
		xattr -c $(BIN); \
		if security find-identity -v -p codesigning 2>/dev/null | grep -q "mad01 Local Signing"; then \
			codesign --force --sign "mad01 Local Signing" -i com.mad01.$(notdir $(BIN)) $(BIN); \
		else \
			codesign --force --sign - $(BIN); \
		fi; \
	fi

test: test-recipes
	go test ./...

test-recipes:
	@for t in $(RECIPE_TESTS); do bash "$$t" || exit 1; done

tidy:
	go mod tidy

fmt:
	golines -m 100 --base-formatter=gofumpt --no-reformat-tags -w .

lint:
	golangci-lint run ./...

clean:
	rm -f $(BIN)

llms:
	@./.github/scripts/llms-check.sh

# The gate: a change is done when this passes after the last edit.
check: build test lint llms
