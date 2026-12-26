# GNU Make + POSIX shell. The public targets build a real consumer of the Go package.
GO ?= go
CMAKE ?= cmake
MAIN ?= ./cmd/pxprobe
NAME ?= pxprobe
# The host queries run while Make is parsing, before build/app.sh is started.
APP_QUERY_ENV :=
ifneq ($(filter app check-app,$(MAKECMDGOALS)),)
APP_QUERY_ENV := GOTOOLCHAIN=local GOPROXY=off GONOPROXY=none GOVCS='*:off' GOWORK=off
endif
HOST_OS := $(shell $(APP_QUERY_ENV) $(GO) env GOHOSTOS)
HOST_ARCH := $(shell $(APP_QUERY_ENV) $(GO) env GOHOSTARCH)
TARGET_OS ?= $(HOST_OS)
TARGET_ARCH ?= $(HOST_ARCH)
TARGET := $(TARGET_OS)-$(TARGET_ARCH)
# `make app` accepts MODE optionally: an unset MODE means "build both modes".
MODE_APP :=
ifneq ($(filter app,$(MAKECMDGOALS)),)
ifeq ($(origin MODE),undefined)
MODE_APP := both
else
MODE_APP := $(MODE)
endif
endif
MODE ?= static
PX_BUILD_DIR := $(CURDIR)/.build/$(TARGET)/$(MODE)
OUT := $(CURDIR)/dist/$(TARGET)/$(MODE)
ARCHIVE := $(CURDIR)/.build/pxlib_0.6.10.orig.tar.xz
URL := https://deb.debian.org/debian/pool/main/p/pxlib/pxlib_0.6.10.orig.tar.xz
MINGW ?= x86_64-w64-mingw32
OBJDUMP ?= $(MINGW)-objdump
CPP_PX :=
CMAKE_TARGET :=
EXT :=
RUN_ENV :=
LINK := -linkmode=external
ifeq ($(TARGET_OS),windows)
  EXT := .exe
  SO := px.dll
  CMAKE_TARGET := -DCMAKE_SYSTEM_NAME=Windows
  ifeq ($(origin CC),default)
    CC := $(MINGW)-gcc
  endif
else ifeq ($(TARGET_OS),darwin)
  SO := libpx.dylib
else ifeq ($(TARGET_OS),linux)
  SO := libpx.so
else
  $(error Unsupported TARGET_OS=$(TARGET_OS))
endif
ifeq ($(MODE),static)
  SHARED := OFF
  TAGS := px_static,px_make
else ifeq ($(MODE),dynamic)
  SHARED := ON
  TAGS := px_make
  ifeq ($(TARGET_OS),linux)
    LINK += -extldflags=-Wl,-rpath,$$ORIGIN
    RUN_ENV := LD_LIBRARY_PATH="$(PX_BUILD_DIR)/lib"
  else ifeq ($(TARGET_OS),darwin)
    LINK += -extldflags=-Wl,-rpath,@loader_path
    RUN_ENV := DYLD_LIBRARY_PATH="$(PX_BUILD_DIR)/lib"
  else
    RUN_ENV := PATH="$(PX_BUILD_DIR)/lib:$$PATH"
    CPP_PX := -DPXLIB_DLL
  endif
else
  $(error MODE must be static or dynamic)
endif
ENV_GO = CGO_ENABLED=1 GOOS=$(TARGET_OS) GOARCH=$(TARGET_ARCH) CC="$(CC)" \
         CGO_CPPFLAGS="-I$(PX_BUILD_DIR)/include $(CPP_PX)" CGO_LDFLAGS="-L$(PX_BUILD_DIR)/lib"
BIN := $(OUT)/$(NAME)$(EXT)

.PHONY: help static dynamic windows-static windows-dynamic test test-static test-dynamic \
        native build check check-static check-dynamic verify vet race run-tests check-consumer app check-app
help:
	@echo 'make static | dynamic | windows-static | windows-dynamic'
	@echo 'make app DIR=/path/to/application [MODE=static|dynamic] (build an external Go module)'
	@echo 'make test | test-static | test-dynamic | check | race MODE=static'
	@echo 'make check-consumer | check-app (external module, both modes)'
	@echo 'make verify MODE=static TARGET_OS=windows TARGET_ARCH=amd64'
	@echo 'Override MAIN=./cmd/myapp NAME=myapp to build your own executable.'

$(ARCHIVE):
	@mkdir -p "$(@D)"
	curl -fLsS --retry 2 "$(URL)" -o "$@.part"
	mv "$@.part" "$@"

static dynamic: $(ARCHIVE)
	@$(MAKE) MODE=$@ build

windows-static windows-dynamic: $(ARCHIVE)
	@$(MAKE) TARGET_OS=windows TARGET_ARCH=amd64 CC=$(MINGW)-gcc MODE=$(@:windows-%=%) verify

native: $(ARCHIVE)
	$(CMAKE) -S build/pxlib -B "$(PX_BUILD_DIR)" -G "Unix Makefiles" \
	  -DARCHIVE="$(ARCHIVE)" -DCMAKE_BUILD_TYPE=Release -DCMAKE_C_COMPILER="$(CC)" \
	  -DBUILD_SHARED_LIBS=$(SHARED) $(CMAKE_TARGET)
	+$(CMAKE) --build "$(PX_BUILD_DIR)" --target px
# Only a host build can supply the native fallback for the IDE.
ifeq ($(TARGET),$(HOST_OS)-$(HOST_ARCH))
	@mkdir -p "$(CURDIR)/.build/include" "$(CURDIR)/.build/lib" "$(CURDIR)/internal/native/include"
	cp "$(PX_BUILD_DIR)/include/"*.h "$(CURDIR)/.build/include/"
	cp "$(PX_BUILD_DIR)/include/paradox.h" "$(CURDIR)/internal/native/include/paradox.h"
	cp "$(PX_BUILD_DIR)/lib/"* "$(CURDIR)/.build/lib/"
endif

build: native
	@mkdir -p "$(OUT)"
	$(ENV_GO) $(GO) build -trimpath -tags='$(TAGS)' -ldflags='$(LINK)' -o "$(BIN)" "$(MAIN)"
ifeq ($(MODE),dynamic)
	cp "$(PX_BUILD_DIR)/lib/$(SO)" "$(OUT)/"
endif

# Build an external Go application: DIR is the root of the consumer module
# (package main). MODE is optional: unset builds both static and dynamic.
# Outputs: dist/<os>-<arch>/app/static/app and dist/<os>-<arch>/app/dynamic/app
# (with the matching pxlib library next to the dynamic executable).
app:
	@sh build/app.sh --repo "$(CURDIR)" --dir "$(DIR)" --mode "$(MODE_APP)" \
	  --target-os "$(TARGET_OS)" --target-arch "$(TARGET_ARCH)" \
	  --cc "$(CC)" --objdump "$(OBJDUMP)"

# Reproducible in-repo test for `make app` using a copy of consumer/ outside
# the checkout. All work products are retained (no cleanup).
check-app:
	@sh build/check-app.sh "$(CURDIR)"

verify: build
	@OBJDUMP="$(OBJDUMP)" sh build/check-link.sh "$(TARGET_OS)" "$(MODE)" "$(BIN)" "$(SO)"

test: test-static test-dynamic
test-static test-dynamic: $(ARCHIVE)
	@$(MAKE) MODE=$(@:test-%=%) run-tests

.PHONY: check-host modern smoke
run-tests vet race modern: check-host native
check-host:
	@test "$(TARGET)" = "$(HOST_OS)-$(HOST_ARCH)" || { echo 'Run tests on the target OS and architecture'; exit 1; }
run-tests:
	$(RUN_ENV) $(ENV_GO) $(GO) test -tags='$(TAGS)' -count=1 -shuffle=on ./...
vet:
	$(ENV_GO) $(GO) vet -tags='$(TAGS)' ./...
race:
	$(RUN_ENV) $(ENV_GO) $(GO) test -tags='$(TAGS)' -race -count=1 ./...

modern:
	$(ENV_GO) $(GO) fix -diff -tags='$(TAGS)' ./...

smoke: check-host verify
ifeq ($(MAIN),./cmd/pxprobe)
	@sh build/check-cli.sh "$(BIN)" "$(CURDIR)/testdata"
endif

check: check-static check-dynamic
check-static check-dynamic: $(ARCHIVE)
	@$(MAKE) MODE=$(@:check-%=%) smoke vet run-tests

check-consumer:
	@$(MAKE) MODE=static native
	@$(MAKE) MODE=dynamic native
	@sh build/check-consumer.sh "$(CURDIR)" static "$(HOST_OS)-$(HOST_ARCH)"
	@sh build/check-consumer.sh "$(CURDIR)" dynamic "$(HOST_OS)-$(HOST_ARCH)"
