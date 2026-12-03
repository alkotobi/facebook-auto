GO ?= go
BIN_DIR := bin
CLI := $(BIN_DIR)/facebook-auto
DESKTOP := $(BIN_DIR)/facebook-auto-desktop
NV_DIR := $(abspath ../nativeView)
NV_BUILD := $(NV_DIR)/build-go-shared

export CGO_LDFLAGS := -L$(NV_BUILD) -Wl,-rpath,$(NV_BUILD)

.PHONY: build test gui nv-lib
build:
	cd go && $(GO) build -o ../$(CLI) ./cmd/facebook-auto
test:
	cd go && $(GO) test ./...
gui: nv-lib
	@mkdir -p $(BIN_DIR)
	cd go && CGO_LDFLAGS="$(CGO_LDFLAGS)" $(GO) build -tags desktop -o ../$(DESKTOP) ./cmd/desktop
nv-lib:
	cmake -S $(NV_DIR) -B $(NV_BUILD) -DNV_BUILD_SHARED=ON -DNV_BUILD_TESTS=OFF -DNV_ENFORCE_FILE_LIMITS=OFF -DCMAKE_BUILD_TYPE=Release
	cmake --build $(NV_BUILD) --target nativeview_shared -j8
