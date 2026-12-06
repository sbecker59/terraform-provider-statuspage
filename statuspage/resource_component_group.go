package statuspage

import (
	"fmt"
	"log"
	"strings"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	sp "github.com/sbecker59/statuspage-api-client-go/api/v1/statuspage"
)

func resourceComponentGroupRead(d *schema.ResourceData, m interface{}) error {
	providerConf := m.(*ProviderConfiguration)
	statuspageClientV1 := providerConf.StatuspageClientV1
	authV1 := providerConf.AuthV1

	name := d.Get("name").(string)
	log.Printf("[INFO] Reading Status Page component '%s'", name)

	componentGroups, _, err := statuspageClientV1.ComponentGroupsAPI.GetPagesPageIdComponentGroupsId(authV1, d.Get("page_id").(string), d.Id()).Execute()

	if err != nil {
		return TranslateClientErrorDiag(err, "failed to get component groups using Status Page API")
	}

	if componentGroups == nil || componentGroups.GetId() == "" {
		d.SetId("")
		return nil
	}

	d.Set("description", componentGroups.GetDescription())
	d.Set("name", componentGroups.GetName())

	// The API returns components in their display order. Unless the order is
	// enforced, keep the order already known in state when the members are the
	// same, so that ordering alone is never reported as drift.
	components := componentGroups.GetComponents()
	if !d.Get("enforce_order").(bool) {
		if prior := toStringList(d.Get("components").([]interface{})); sameMembers(prior, components) {
			components = prior
		}
	}
	d.Set("components", components)

	return nil
}

func resourceComponentGroupCreate(d *schema.ResourceData, m interface{}) error {

	providerConf := m.(*ProviderConfiguration)
	statuspageClientV1 := providerConf.StatuspageClientV1
	authV1 := providerConf.AuthV1

	name := d.Get("name").(string)
	description := d.Get("description").(string)
	components := toStringList(d.Get("components").([]interface{}))

	var componentGroup sp.PostPagesPageIdComponentGroupsComponentGroup

	componentGroup.SetName(name)
	componentGroup.SetComponents(components)
	componentGroup.SetDescription(description)

	o := *sp.NewPostPagesPageIdComponentGroups()
	o.SetComponentGroup(componentGroup)

	log.Printf("[INFO] Creating Status Page componant groups '%s'", name)
	resp, _, err := statuspageClientV1.ComponentGroupsAPI.PostPagesPageIdComponentGroups(authV1, d.Get("page_id").(string)).PostPagesPageIdComponentGroups(o).Execute()

	if err != nil {
		return TranslateClientErrorDiag(err, "failed to create component groups using Status Page API")
	}

	d.SetId(resp.GetId())

	if d.Get("enforce_order").(bool) {
		if err := reorderComponentGroup(d, m, components); err != nil {
			return err
		}
	}

	return resourceComponentGroupRead(d, m)

}

func resourceComponentGroupUpdate(d *schema.ResourceData, m interface{}) error {
	components := toStringList(d.Get("components").([]interface{}))

	if err := patchComponentGroup(d, m, components); err != nil {
		return err
	}

	if d.Get("enforce_order").(bool) {
		if err := reorderComponentGroup(d, m, components); err != nil {
			return err
		}
	}

	return resourceComponentGroupRead(d, m)
}

// patchComponentGroup sends the group's name and description with the given
// list of member components.
func patchComponentGroup(d *schema.ResourceData, m interface{}, components []string) error {
	providerConf := m.(*ProviderConfiguration)
	statuspageClientV1 := providerConf.StatuspageClientV1
	authV1 := providerConf.AuthV1

	name := d.Get("name").(string)

	var componentGroup sp.PatchPagesPageIdComponentGroupsComponentGroup

	componentGroup.SetName(name)
	componentGroup.SetComponents(components)
	componentGroup.SetDescription(d.Get("description").(string))

	o := *sp.NewPatchPagesPageIdComponentGroups()
	o.SetComponentGroup(componentGroup)

	log.Printf("[INFO] Update Status Page componant group '%s'", name)
	_, _, err := statuspageClientV1.ComponentGroupsAPI.PatchPagesPageIdComponentGroupsId(authV1, d.Get("page_id").(string), d.Id()).PatchPagesPageIdComponentGroups(o).Execute()

	if err != nil {
		return TranslateClientErrorDiag(err, "failed to update component group using Status Page API")
	}

	return nil
}

// reorderComponentGroup makes the group's display order match want.
//
// The Statuspage API offers no way to set a component's position, and it
// ignores the order of the components list on update. What it does do is
// append a component to the end of the group when it is added. So the
// components that are out of place are removed from the group, then added
// back one at a time in the wanted order.
func reorderComponentGroup(d *schema.ResourceData, m interface{}, want []string) error {
	current, err := getComponentGroupOrder(d, m)
	if err != nil {
		return err
	}

	keep := orderedPrefixLen(current, want)
	if keep == len(want) && len(current) == len(want) {
		return nil
	}

	log.Printf("[INFO] Reordering Status Page component group '%s': moving %d component(s) to the end", d.Id(), len(want)-keep)

	// Components must never be empty in a request, so always keep at least one.
	start := keep
	if start < 1 {
		start = 1
	}
	for n := start; n <= len(want); n++ {
		if err := patchComponentGroup(d, m, want[:n]); err != nil {
			return err
		}
	}

	got, err := getComponentGroupOrder(d, m)
	if err != nil {
		return err
	}
	if !equalStrings(got, want) {
		return fmt.Errorf("component group %s: Statuspage did not apply the requested order: want %v, got %v", d.Id(), want, got)
	}

	return nil
}

func getComponentGroupOrder(d *schema.ResourceData, m interface{}) ([]string, error) {
	providerConf := m.(*ProviderConfiguration)

	group, _, err := providerConf.StatuspageClientV1.ComponentGroupsAPI.GetPagesPageIdComponentGroupsId(providerConf.AuthV1, d.Get("page_id").(string), d.Id()).Execute()
	if err != nil {
		return nil, TranslateClientErrorDiag(err, "failed to get component group using Status Page API")
	}

	return group.GetComponents(), nil
}

// orderedPrefixLen returns the length of the longest prefix of want whose
// elements all appear in current, in the same relative order. Those can stay
// where they are; every component after them has to be moved to the end.
func orderedPrefixLen(current, want []string) int {
	index := make(map[string]int, len(current))
	for i, id := range current {
		index[id] = i
	}

	last := -1
	for n, id := range want {
		i, ok := index[id]
		if !ok || i <= last {
			return n
		}
		last = i
	}

	return len(want)
}

func toStringList(values []interface{}) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = fmt.Sprint(v)
	}
	return out
}

func sameMembers(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	count := make(map[string]int, len(a))
	for _, v := range a {
		count[v]++
	}
	for _, v := range b {
		if count[v] == 0 {
			return false
		}
		count[v]--
	}
	return true
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// suppressComponentsOrderDiff ignores a change in the order of components
// unless enforce_order is set.
func suppressComponentsOrderDiff(_, _, _ string, d *schema.ResourceData) bool {
	if d.Get("enforce_order").(bool) {
		return false
	}

	o, n := d.GetChange("components")
	return sameMembers(toStringList(o.([]interface{})), toStringList(n.([]interface{})))
}

func resourceComponentGroupDelete(d *schema.ResourceData, m interface{}) error {
	providerConf := m.(*ProviderConfiguration)
	statuspageClientV1 := providerConf.StatuspageClientV1
	authV1 := providerConf.AuthV1

	_, _, err := statuspageClientV1.ComponentGroupsAPI.DeletePagesPageIdComponentGroupsId(authV1, d.Get("page_id").(string), d.Id()).Execute()

	if err != nil {
		return TranslateClientErrorDiag(err, "failed to delete component using Status Page API")
	}

	return nil
}

func resourceComponentGroupImport(d *schema.ResourceData, m interface{}) ([]*schema.ResourceData, error) {
	if len(strings.Split(d.Id(), "/")) != 2 {
		return []*schema.ResourceData{}, fmt.Errorf("[ERROR] Invalid resource format: %s. Please use 'page-id/component-group-id'", d.Id())
	}

	pageID := strings.Split(d.Id(), "/")[0]
	componentGroupID := strings.Split(d.Id(), "/")[1]

	log.Printf("[INFO] Importing Component Group %s from Page %s", componentGroupID, pageID)

	d.Set("page_id", pageID)
	d.Set("enforce_order", false)
	d.SetId(componentGroupID)

	err := resourceComponentGroupRead(d, m)

	return []*schema.ResourceData{d}, err
}

// componentGroupWarning is shown at the top of the resource documentation.
const componentGroupWarning = `~> **Warning:** ` + "`enforce_order`" + ` works around an API limitation: Statuspage cannot set a component's position. ` +
	`To reorder a group, the provider removes the misplaced components from the group and adds them back in order. ` +
	`While this happens, those components briefly show outside the group on the public status page, ` +
	`and each component moved costs extra API requests, which can hit Statuspage's rate limit on large groups. ` +
	`It also overrides any order set in the Statuspage UI, and the first apply after turning it on may reorder an existing group.`

func resourceComponentGroup() *schema.Resource {
	return &schema.Resource{
		Description: "Manages a group of components on a Statuspage page.\n\n" + componentGroupWarning,
		Create:      resourceComponentGroupCreate,
		Read:        resourceComponentGroupRead,
		Update:      resourceComponentGroupUpdate,
		Delete:      resourceComponentGroupDelete,
		Importer: &schema.ResourceImporter{
			State: resourceComponentGroupImport,
		},
		Schema: map[string]*schema.Schema{
			"page_id": {
				Type:        schema.TypeString,
				Description: "the ID of the page this component group belongs to",
				Required:    true,
				ForceNew:    true,
			},
			"name": {
				Type:        schema.TypeString,
				Description: "Display name for this component group",
				Required:    true,
			},
			"description": {
				Type:        schema.TypeString,
				Description: "More detailed description for this component group",
				Optional:    true,
			},
			"components": {
				Type:             schema.TypeList,
				Description:      "An array with the IDs of the components in this group. Their order is the display order on the status page only when `enforce_order` is `true`.",
				Required:         true,
				DiffSuppressFunc: suppressComponentsOrderDiff,
				Elem: &schema.Schema{
					Type: schema.TypeString,
				},
			},
			"enforce_order": {
				Type:        schema.TypeBool,
				Description: "Keep the components displayed in the order of the `components` list. The Statuspage API cannot set a position, so when the order differs the provider removes the misplaced components from the group and adds them back in order; they briefly appear outside the group on the status page while this happens. Defaults to `false`, which ignores the order of `components`.",
				Optional:    true,
				Default:     false,
			},
		},
	}
}
