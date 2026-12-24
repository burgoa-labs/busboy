# busboy: build and install. "make install" puts busboy in ~/go/bin and adds the bb symlink next to it.
PREFIX ?= $(HOME)/go/bin

.PHONY: build test install site stress stress-quick

build:
	CGO_ENABLED=0 go build -o busboy ./cmd/busboy

test:
	CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test ./...

# Stress harness (scripts/stress.sh): scale, concurrency, crashes, dev-cycle loops, external
# failures, MCP, live map, race + fuzz, and a read-only soak on this Mac. Everything that moves or
# deletes runs in a throwaway HOME under $TMPDIR. AREAS picks a subset, e.g. make stress AREAS="crash mcp".
stress:
	scripts/stress.sh $(AREAS)

# A faster pass (smaller fixtures, fewer loops, no real-machine soak) for day-to-day changes.
stress-quick:
	STRESS_FILES=20000 STRESS_WORKTREES=24 STRESS_LOOPS=8 STRESS_KILLS=6 STRESS_FUZZTIME=5s \
		scripts/stress.sh scale concurrency crash devcycle external mcp live

# site/ is the static busboy.sh site (Cloudflare Pages, no build step). This regenerates its command
# reference (from busboy help), its changelog (from CHANGELOG.md) and the shared header and footer.
site:
	mkdir -p "$${TMPDIR:-/tmp}/busboy-site"
	CGO_ENABLED=0 go build -o "$${TMPDIR:-/tmp}/busboy-site/busboy" ./cmd/busboy
	node scripts/site.mjs "$${TMPDIR:-/tmp}/busboy-site/busboy"

# The bb alias is refused only when some other bb is on PATH. Our own symlink
# (bb -> busboy, relative or absolute, possibly reached through another PATH entry) is fine.
install:
	@found="$$(command -v bb 2>/dev/null || true)"; own=0; \
	if [ -n "$$found" ] && [ -L "$$found" ]; then \
		t="$$(readlink "$$found")"; case "$$t" in /*) ;; *) t="$$(dirname "$$found")/$$t" ;; esac; \
		if [ "$$(basename "$$t")" = "busboy" ] && [ "$$(cd "$$(dirname "$$t")" 2>/dev/null && pwd -P)" = "$$(cd "$(PREFIX)" 2>/dev/null && pwd -P)" ]; then own=1; fi; \
	fi; \
	if [ -n "$$found" ] && [ "$$own" = 0 ]; then echo "bb already exists on PATH ($$found); not installing the alias"; exit 1; fi
	mkdir -p "$(PREFIX)"
	CGO_ENABLED=0 go build -o "$(PREFIX)/busboy" ./cmd/busboy
	ln -sfn busboy "$(PREFIX)/bb"
	@echo "installed $(PREFIX)/busboy and $(PREFIX)/bb -> busboy"
