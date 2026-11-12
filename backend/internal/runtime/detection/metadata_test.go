package detection

import "testing"

func TestCatalogCoversDetectionEnums(t *testing.T) {
	catalog := Catalog()
	if len(catalog.Families) != len(Families) {
		t.Fatalf("families=%d want=%d", len(catalog.Families), len(Families))
	}
	for i, family := range Families {
		if catalog.Families[i].Value != string(family) {
			t.Fatalf("family[%d]=%q want=%q", i, catalog.Families[i].Value, family)
		}
		if catalog.Families[i].Label == "" {
			t.Fatalf("family %q 缺少标签", family)
		}
	}
	if len(catalog.Verdicts) != 4 {
		t.Fatalf("verdicts=%d want=4", len(catalog.Verdicts))
	}
	if len(catalog.Statuses) != 6 {
		t.Fatalf("statuses=%d want=6", len(catalog.Statuses))
	}
	if len(catalog.CoverageStates) != 4 {
		t.Fatalf("coverage_states=%d want=4", len(catalog.CoverageStates))
	}
}
