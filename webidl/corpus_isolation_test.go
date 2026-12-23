package webidl

import (
	"os"
	"path/filepath"
	"testing"
)

// TestCorporaAreSeparateModules guards the isolation script/setup provides. Each
// cloned corpus must hold its own go.mod, which is what makes the Go tool leave
// it out of `./...`. Without it, build, vet and test walk into whatever Go
// packages a corpus carries (webidl2.js/node_modules has one), and nothing else
// would report the regression.
func TestCorporaAreSeparateModules(t *testing.T) {
	for _, corpus := range []string{"spec", "webidl2.js", "webref"} {
		dir := filepath.Join("..", corpus)
		if _, err := os.Stat(dir); err != nil {
			continue // not cloned; the corpus tests skip themselves too
		}
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
			t.Errorf("%s is cloned but has no go.mod, so `./...` descends into it; run ./script/setup", corpus)
		}
	}
}
