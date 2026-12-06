package statuspage

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

func TestOrderedPrefixLen(t *testing.T) {
	cases := []struct {
		name    string
		current []string
		want    []string
		keep    int
	}{
		{"already ordered", []string{"a", "b", "c"}, []string{"a", "b", "c"}, 3},
		{"swap last two", []string{"a", "b", "c"}, []string{"a", "c", "b"}, 2},
		{"reverse", []string{"a", "b", "c"}, []string{"c", "b", "a"}, 1},
		{"first moved to end", []string{"a", "b", "c"}, []string{"b", "c", "a"}, 2},
		{"last moved to front", []string{"a", "b", "c"}, []string{"c", "a", "b"}, 1},
		{"missing component", []string{"a", "c"}, []string{"a", "b", "c"}, 1},
		{"first missing", []string{"b"}, []string{"a", "b"}, 0},
		{"empty", nil, nil, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := orderedPrefixLen(tc.current, tc.want); got != tc.keep {
				t.Errorf("orderedPrefixLen(%v, %v) = %d, want %d", tc.current, tc.want, got, tc.keep)
			}
		})
	}
}

// fakeGroup mimics how Statuspage handles an update of a group's components:
// components already in the group keep their order, whatever the order sent,
// and new ones are appended at the end in the order sent.
func fakeGroup(current, sent []string) []string {
	inSent := make(map[string]bool, len(sent))
	for _, id := range sent {
		inSent[id] = true
	}

	var out []string
	kept := make(map[string]bool)
	for _, id := range current {
		if inSent[id] {
			out = append(out, id)
			kept[id] = true
		}
	}
	for _, id := range sent {
		if !kept[id] {
			out = append(out, id)
		}
	}
	return out
}

// TestReorderSequence replays the requests reorderComponentGroup sends against
// fakeGroup and checks that the group ends up in the wanted order.
func TestReorderSequence(t *testing.T) {
	cases := [][2][]string{
		{{"a", "b", "c", "d"}, {"d", "c", "b", "a"}},
		{{"a", "b", "c", "d"}, {"b", "a", "d", "c"}},
		{{"a", "b", "c", "d"}, {"a", "b", "d", "c"}},
		{{"a", "b"}, {"b", "a"}},
		{{"a"}, {"a"}},
	}

	for _, tc := range cases {
		current, want := tc[0], tc[1]

		start := orderedPrefixLen(current, want)
		if start < 1 {
			start = 1
		}
		group := current
		requests := 0
		for n := start; n <= len(want); n++ {
			group = fakeGroup(group, want[:n])
			requests++
		}

		if !equalStrings(group, want) {
			t.Errorf("reorder %v -> %v: got %v", current, want, group)
		}
		t.Logf("reorder %v -> %v in %d request(s)", current, want, requests)
	}
}

func TestSameMembers(t *testing.T) {
	if !sameMembers([]string{"a", "b"}, []string{"b", "a"}) {
		t.Error("same members in another order should match")
	}
	if sameMembers([]string{"a", "b"}, []string{"a", "c"}) {
		t.Error("different members should not match")
	}
	if sameMembers([]string{"a", "a"}, []string{"a", "b"}) {
		t.Error("duplicates should be counted")
	}
}

// --- Create/Read/Update/Delete against a fake Statuspage -------------------

// fakeStatuspage serves a single component group (page "p1", group "g1") and
// behaves like the live API: on update, components already in the group keep
// their order and new ones are appended at the end.
type fakeStatuspage struct {
	mu         sync.Mutex
	components []string
	// sortOnCreate stores the components sorted on creation, so that a
	// reorder is needed right after the group is created.
	sortOnCreate bool
	// sortOnUpdate ignores the order entirely, as an API that does not
	// append would; reordering can then never succeed.
	sortOnUpdate bool
	// emptyGet makes GET return a group without an id.
	emptyGet bool
	// fail returns the HTTP status to answer the n-th (1-based) request of
	// a method with, or 0 to answer normally.
	fail  func(method string, n int) int
	calls map[string]int
}

func (f *fakeStatuspage) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()

		if f.calls == nil {
			f.calls = map[string]int{}
		}
		f.calls[r.Method]++
		if f.fail != nil {
			if status := f.fail(r.Method, f.calls[r.Method]); status != 0 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				w.Write([]byte(`{"error":"boom"}`))
				return
			}
		}

		var body struct {
			ComponentGroup struct {
				Components []string `json:"components"`
			} `json:"component_group"`
		}
		if r.Method == http.MethodPost || r.Method == http.MethodPatch {
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode %s body: %v", r.Method, err)
			}
		}
		sent := body.ComponentGroup.Components
		status := http.StatusOK

		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/pages/p1/component-groups":
			f.components = append([]string(nil), sent...)
			if f.sortOnCreate {
				sort.Strings(f.components)
			}
			status = http.StatusCreated
		case r.URL.Path != "/pages/p1/component-groups/g1":
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		case r.Method == http.MethodPatch:
			if f.sortOnUpdate {
				f.components = append([]string(nil), sent...)
				sort.Strings(f.components)
			} else {
				f.components = fakeGroup(f.components, sent)
			}
		case r.Method == http.MethodGet && f.emptyGet:
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{}`))
			return
		case r.Method == http.MethodGet, r.Method == http.MethodDelete:
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"id":         "g1",
			"page_id":    "p1",
			"name":       "G",
			"components": f.components,
		})
	}
}

func newComponentGroupTest(t *testing.T, f *fakeStatuspage, attrs map[string]interface{}) (*schema.ResourceData, *ProviderConfiguration) {
	t.Helper()
	client, authV1 := newTestPagesClient(t, f.handler(t))

	base := map[string]interface{}{"page_id": "p1", "name": "G"}
	for k, v := range attrs {
		base[k] = v
	}
	d := schema.TestResourceDataRaw(t, resourceComponentGroup().Schema, base)
	return d, &ProviderConfiguration{StatuspageClientV1: client, AuthV1: authV1}
}

func componentsOf(d *schema.ResourceData) []string {
	return toStringList(d.Get("components").([]interface{}))
}

func TestUnitComponentGroupCreate_EnforceOrderReorders(t *testing.T) {
	f := &fakeStatuspage{sortOnCreate: true}
	d, m := newComponentGroupTest(t, f, map[string]interface{}{
		"components":    []interface{}{"c", "a", "b"},
		"enforce_order": true,
	})

	if err := resourceComponentGroupCreate(d, m); err != nil {
		t.Fatalf("create: %v", err)
	}
	if want := []string{"c", "a", "b"}; !equalStrings(f.components, want) {
		t.Errorf("group order = %v, want %v", f.components, want)
	}
	if want := []string{"c", "a", "b"}; !equalStrings(componentsOf(d), want) {
		t.Errorf("state components = %v, want %v", componentsOf(d), want)
	}
}

func TestUnitComponentGroupCreate_WithoutEnforceOrderLeavesOrder(t *testing.T) {
	f := &fakeStatuspage{sortOnCreate: true}
	d, m := newComponentGroupTest(t, f, map[string]interface{}{
		"components": []interface{}{"c", "a", "b"},
	})

	if err := resourceComponentGroupCreate(d, m); err != nil {
		t.Fatalf("create: %v", err)
	}
	if f.calls[http.MethodPatch] != 0 {
		t.Errorf("sent %d PATCH request(s), want none", f.calls[http.MethodPatch])
	}
	// State keeps the configured order, so ordering is not reported as drift.
	if want := []string{"c", "a", "b"}; !equalStrings(componentsOf(d), want) {
		t.Errorf("state components = %v, want %v", componentsOf(d), want)
	}
}

func TestUnitComponentGroupUpdate_EnforceOrder(t *testing.T) {
	f := &fakeStatuspage{components: []string{"a", "b", "c", "d"}}
	d, m := newComponentGroupTest(t, f, map[string]interface{}{
		"components":    []interface{}{"a", "d", "e", "b"},
		"enforce_order": true,
	})
	d.SetId("g1")

	if err := resourceComponentGroupUpdate(d, m); err != nil {
		t.Fatalf("update: %v", err)
	}
	if want := []string{"a", "d", "e", "b"}; !equalStrings(f.components, want) {
		t.Errorf("group order = %v, want %v", f.components, want)
	}
}

func TestUnitComponentGroupUpdate_AlreadyOrderedSendsOnePatch(t *testing.T) {
	f := &fakeStatuspage{components: []string{"a", "b"}}
	d, m := newComponentGroupTest(t, f, map[string]interface{}{
		"components":    []interface{}{"a", "b"},
		"enforce_order": true,
	})
	d.SetId("g1")

	if err := resourceComponentGroupUpdate(d, m); err != nil {
		t.Fatalf("update: %v", err)
	}
	if f.calls[http.MethodPatch] != 1 {
		t.Errorf("sent %d PATCH request(s), want 1", f.calls[http.MethodPatch])
	}
}

func TestUnitComponentGroupUpdate_OrderNotApplied(t *testing.T) {
	f := &fakeStatuspage{components: []string{"a", "b"}, sortOnUpdate: true}
	d, m := newComponentGroupTest(t, f, map[string]interface{}{
		"components":    []interface{}{"b", "a"},
		"enforce_order": true,
	})
	d.SetId("g1")

	err := resourceComponentGroupUpdate(d, m)
	if err == nil || !strings.Contains(err.Error(), "did not apply the requested order") {
		t.Fatalf("update error = %v, want an order error", err)
	}
}

func TestUnitComponentGroupRead(t *testing.T) {
	t.Run("keeps prior order without enforce_order", func(t *testing.T) {
		f := &fakeStatuspage{components: []string{"a", "b"}}
		d, m := newComponentGroupTest(t, f, map[string]interface{}{"components": []interface{}{"b", "a"}})
		d.SetId("g1")
		if err := resourceComponentGroupRead(d, m); err != nil {
			t.Fatal(err)
		}
		if want := []string{"b", "a"}; !equalStrings(componentsOf(d), want) {
			t.Errorf("components = %v, want %v", componentsOf(d), want)
		}
	})

	t.Run("uses API order when members differ", func(t *testing.T) {
		f := &fakeStatuspage{components: []string{"a", "c"}}
		d, m := newComponentGroupTest(t, f, map[string]interface{}{"components": []interface{}{"b", "a"}})
		d.SetId("g1")
		if err := resourceComponentGroupRead(d, m); err != nil {
			t.Fatal(err)
		}
		if want := []string{"a", "c"}; !equalStrings(componentsOf(d), want) {
			t.Errorf("components = %v, want %v", componentsOf(d), want)
		}
	})

	t.Run("uses API order with enforce_order", func(t *testing.T) {
		f := &fakeStatuspage{components: []string{"a", "b"}}
		d, m := newComponentGroupTest(t, f, map[string]interface{}{"components": []interface{}{"b", "a"}, "enforce_order": true})
		d.SetId("g1")
		if err := resourceComponentGroupRead(d, m); err != nil {
			t.Fatal(err)
		}
		if want := []string{"a", "b"}; !equalStrings(componentsOf(d), want) {
			t.Errorf("components = %v, want %v", componentsOf(d), want)
		}
	})

	t.Run("group without id is removed from state", func(t *testing.T) {
		f := &fakeStatuspage{emptyGet: true}
		d, m := newComponentGroupTest(t, f, map[string]interface{}{"components": []interface{}{"a"}})
		d.SetId("g1")
		if err := resourceComponentGroupRead(d, m); err != nil {
			t.Fatal(err)
		}
		if d.Id() != "" {
			t.Errorf("id = %q, want empty", d.Id())
		}
	})
}

func TestUnitComponentGroup_APIErrors(t *testing.T) {
	failNth := func(method string, nth int) func(string, int) int {
		return func(m string, n int) int {
			if m == method && n == nth {
				return http.StatusInternalServerError
			}
			return 0
		}
	}

	cases := []struct {
		name   string
		f      *fakeStatuspage
		create bool
		run    func(*schema.ResourceData, interface{}) error
	}{
		{"create POST", &fakeStatuspage{fail: failNth(http.MethodPost, 1)}, true, resourceComponentGroupCreate},
		{"create reorder GET", &fakeStatuspage{sortOnCreate: true, fail: failNth(http.MethodGet, 1)}, true, resourceComponentGroupCreate},
		{"update PATCH", &fakeStatuspage{components: []string{"a", "b"}, fail: failNth(http.MethodPatch, 1)}, false, resourceComponentGroupUpdate},
		{"update reorder GET", &fakeStatuspage{components: []string{"a", "b"}, fail: failNth(http.MethodGet, 1)}, false, resourceComponentGroupUpdate},
		{"update reorder PATCH", &fakeStatuspage{components: []string{"a", "b"}, fail: failNth(http.MethodPatch, 2)}, false, resourceComponentGroupUpdate},
		{"update final GET", &fakeStatuspage{components: []string{"a", "b"}, fail: failNth(http.MethodGet, 2)}, false, resourceComponentGroupUpdate},
		{"read GET", &fakeStatuspage{fail: failNth(http.MethodGet, 1)}, false, resourceComponentGroupRead},
		{"delete", &fakeStatuspage{fail: failNth(http.MethodDelete, 1)}, false, resourceComponentGroupDelete},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, m := newComponentGroupTest(t, tc.f, map[string]interface{}{
				"components":    []interface{}{"b", "a"},
				"enforce_order": true,
			})
			if !tc.create {
				d.SetId("g1")
			}
			if err := tc.run(d, m); err == nil {
				t.Fatal("got nil error, want the API error")
			}
		})
	}
}

func TestUnitComponentGroupDelete(t *testing.T) {
	f := &fakeStatuspage{components: []string{"a"}}
	d, m := newComponentGroupTest(t, f, map[string]interface{}{"components": []interface{}{"a"}})
	d.SetId("g1")
	if err := resourceComponentGroupDelete(d, m); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if f.calls[http.MethodDelete] != 1 {
		t.Errorf("sent %d DELETE request(s), want 1", f.calls[http.MethodDelete])
	}
}

func TestUnitComponentGroupImport(t *testing.T) {
	f := &fakeStatuspage{components: []string{"b", "a"}}
	d, m := newComponentGroupTest(t, f, nil)
	d.SetId("p1/g1")

	res, err := resourceComponentGroupImport(d, m)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(res) != 1 || d.Id() != "g1" || d.Get("page_id") != "p1" {
		t.Errorf("import: id=%q page_id=%v", d.Id(), d.Get("page_id"))
	}
	if want := []string{"b", "a"}; !equalStrings(componentsOf(d), want) {
		t.Errorf("components = %v, want %v", componentsOf(d), want)
	}

	d.SetId("invalid")
	if _, err := resourceComponentGroupImport(d, m); err == nil {
		t.Error("import of an invalid id: got nil error")
	}
}

// --- Plan: the order of components is ignored unless enforce_order is set ---

func TestUnitComponentGroupDiff_Order(t *testing.T) {
	state := func(enforce string) *terraform.InstanceState {
		return &terraform.InstanceState{
			ID: "g1",
			Attributes: map[string]string{
				"id": "g1", "page_id": "p1", "name": "G",
				"components.#": "2", "components.0": "a", "components.1": "b",
				"enforce_order": enforce,
			},
		}
	}
	config := func(enforce bool, components ...interface{}) *terraform.ResourceConfig {
		return terraform.NewResourceConfigRaw(map[string]interface{}{
			"page_id": "p1", "name": "G", "components": components, "enforce_order": enforce,
		})
	}
	hasComponentsDiff := func(diff *terraform.InstanceDiff) bool {
		if diff == nil {
			return false
		}
		for k, v := range diff.Attributes {
			if strings.HasPrefix(k, "components.") && v.Old != v.New {
				return true
			}
		}
		return false
	}

	r := resourceComponentGroup()
	ctx := context.Background()

	diff, err := r.Diff(ctx, state("false"), config(false, "b", "a"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if hasComponentsDiff(diff) {
		t.Errorf("reordering without enforce_order produced a diff: %#v", diff.Attributes)
	}

	diff, err = r.Diff(ctx, state("true"), config(true, "b", "a"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !hasComponentsDiff(diff) {
		t.Error("reordering with enforce_order produced no diff")
	}

	diff, err = r.Diff(ctx, state("false"), config(false, "a", "c"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !hasComponentsDiff(diff) {
		t.Error("changing members without enforce_order produced no diff")
	}
}

func TestUnitReorderComponentGroup_FirstComponentMissing(t *testing.T) {
	// The first wanted component is not in the group yet: nothing can stay in
	// place, and requests must still never send an empty list.
	f := &fakeStatuspage{components: []string{"b"}}
	d, m := newComponentGroupTest(t, f, map[string]interface{}{"components": []interface{}{"a", "b"}})
	d.SetId("g1")

	if err := reorderComponentGroup(d, m, []string{"a", "b"}); err != nil {
		t.Fatalf("reorder: %v", err)
	}
	if want := []string{"a", "b"}; !equalStrings(f.components, want) {
		t.Errorf("group order = %v, want %v", f.components, want)
	}
}

func TestEqualStrings(t *testing.T) {
	if equalStrings([]string{"a"}, []string{"a", "b"}) {
		t.Error("lists of different lengths should differ")
	}
	if equalStrings([]string{"a", "b"}, []string{"b", "a"}) {
		t.Error("lists in a different order should differ")
	}
	if !equalStrings([]string{"a", "b"}, []string{"a", "b"}) {
		t.Error("identical lists should be equal")
	}
}
