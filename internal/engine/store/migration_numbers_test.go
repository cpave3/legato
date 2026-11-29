package store

import (
	"strings"
	"testing"
)

// shippedDuplicateNumbers are migration numbers released with two files each.
// Their databases hold both, so they stay; no new number may join them. 163
// shipped twice in v0.32.1 (163_managed_hook_states, 163_native_security_
// incidents): the ledger keeps each migration's name by position, so
// renaming either would refuse every database that release migrated.
var shippedDuplicateNumbers = map[string]bool{"120": true, "121": true, "163": true}

// A migration's ledger row is its position among the sorted names, so two
// branches that each add migration N reorder the ledger of a database that ran
// one of them before the other merged (163 in LEG-686 and LEG-694).
func TestNoTwoMigrationsShareANumber(t *testing.T) {
	seen := map[string]string{}
	for _, name := range migrations {
		number, _, _ := strings.Cut(name, "_")
		if other, ok := seen[number]; ok && !shippedDuplicateNumbers[number] {
			t.Errorf("migrations %s and %s share the number %s: give the newer one the next free number", other, name, number)
		}
		seen[number] = name
	}
}
