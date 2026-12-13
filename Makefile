# Front door for building, testing and deploying Guitu; the steps live in scripts/.
#
#   make test                       Go suite under -race, extension tests and typecheck
#   make build                      static Linux binaries in build/linux-amd64/
#   make deploy HOST=user@host ROLE=api|node|exit
#   make smoke                      local two hop smoke test

GOOS   ?= linux
GOARCH ?= amd64
OUT    := build/$(GOOS)-$(GOARCH)
BINARIES := guitu-api guitu-proxy guitu-exit

.PHONY: test test-go test-extension build deploy smoke clean

test: test-go test-extension

test-go:
	go -C proxy vet ./...
	go -C proxy test -race -count=1 ./...

test-extension:
	pnpm -C extension test
	pnpm -C extension typecheck

build: $(addprefix $(OUT)/,$(BINARIES))

$(OUT)/%: FORCE
	CGO_ENABLED=0 GOOS=$(GOOS) GOARCH=$(GOARCH) go -C proxy build -trimpath -ldflags "-s -w" -o ../$@ ./cmd/$*

.PHONY: package
package:
	bash scripts/package.sh

deploy: build
	@test -n "$(HOST)" || { echo "HOST is required, as in make deploy HOST=user@host ROLE=node"; exit 2; }
	@test -n "$(ROLE)" || { echo "ROLE is required: api, node or exit"; exit 2; }
	bash scripts/deploy.sh "$(HOST)" "$(ROLE)" "$(OUT)"

smoke:
	bash scripts/smoke-tunnel.sh

clean:
	rm -rf build

FORCE:
