GO ?= go
BIN_DIR := bin
CLI := $(BIN_DIR)/facebook-auto
DESKTOP := $(BIN_DIR)/facebook-auto-desktop
APP_BUNDLE := $(BIN_DIR)/FacebookAuto.app
APP_DISPLAY ?= Facebook Auto
APP_EXEC ?= FacebookAuto
# Source PNG for the app icon.
LOGO ?= data/logo_mig_logo_grn.png

NV_DIR := $(abspath ../nativeView)
NV_BUILD := $(NV_DIR)/build-go-shared

export CGO_LDFLAGS := -L$(NV_BUILD) -Wl,-rpath,$(NV_BUILD)

# "Every build" produces the .app: the default target builds the CLI, the native
# desktop binary, and wraps the latter in a macOS bundle.
.DEFAULT_GOAL := all
.PHONY: all build gui bundle rebuild-bundle test nv-lib

all: build bundle

# Fast path: CLI only (used by CI / where you don't need the GUI).
build:
	cd go && $(GO) build -o ../$(CLI) ./cmd/facebook-auto

# Run the test suite.
test:
	cd go && $(GO) test ./...

# GUI alias: the .app bundle wraps the desktop binary.
gui: bundle

# Build the native desktop binary (compiles the shared nativeView lib first) and
# wrap it in a double-clickable macOS .app at $(APP_BUNDLE).
bundle: nv-lib
	@mkdir -p "$(BIN_DIR)"
	cd go && $(GO) build -tags desktop -o ../$(DESKTOP) ./cmd/desktop
	@DESKTOP_BIN="$(DESKTOP)" \
		APP_BUNDLE="$(APP_BUNDLE)" \
		APP_ROOT="$(CURDIR)" \
		APP_DISPLAY="$(APP_DISPLAY)" \
		APP_EXEC="$(APP_EXEC)" \
		APP_BUNDLE_ID="com.merhab.facebook-auto" \
		LOGO="$(LOGO)" \
		sh scripts/make-bundle.sh
	@echo "GUI binary: $(DESKTOP)"
	@echo "App bundle: $(APP_BUNDLE)"

# Re-wrap the already-built desktop binary into the .app without the Go/NV step.
rebuild-bundle:
	@DESKTOP_BIN="$(DESKTOP)" \
		APP_BUNDLE="$(APP_BUNDLE)" \
		APP_ROOT="$(CURDIR)" \
		APP_DISPLAY="$(APP_DISPLAY)" \
		APP_EXEC="$(APP_EXEC)" \
		APP_BUNDLE_ID="com.merhab.facebook-auto" \
		LOGO="$(LOGO)" \
		sh scripts/make-bundle.sh

nv-lib:
	cmake -S $(NV_DIR) -B $(NV_BUILD) -DNV_BUILD_SHARED=ON -DNV_BUILD_TESTS=OFF -DNV_ENFORCE_FILE_LIMITS=OFF -DCMAKE_BUILD_TYPE=Release
	cmake --build $(NV_BUILD) --target nativeview_shared -j8
