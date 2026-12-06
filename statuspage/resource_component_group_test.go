package statuspage

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/resource"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

func TestAccStatuspageComponentGroup_Basic(t *testing.T) {

	rid := acctest.RandIntRange(1, 99)

	resource.Test(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		Providers:    testAccProviders,
		CheckDestroy: testAccCheckStatuspageComponentGroupDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccCheckComponentGroupConfig(rid),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrSet("statuspage_component_group.default", "id"),
					resource.TestCheckResourceAttr("statuspage_component_group.default", "description", "Acc. Tests"),
					resource.TestCheckResourceAttr("statuspage_component_group.default", "components.#", "1"),
				),
			},
			{
				Config: testAccCheckComponentGroupConfigUpdated(rid),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrSet("statuspage_component_group.default", "id"),
					resource.TestCheckResourceAttr("statuspage_component_group.default", "description", "Acc. Tests"),
					resource.TestCheckResourceAttr("statuspage_component_group.default", "components.#", "2"),
				),
			},
		},
	})
}

func testAccCheckComponentGroupConfig(rand int) string {
	return fmt.Sprintf(`
	variable "component_name" {
		default = "tf-testacc-component-group-%d"
	}
	variable "pageid" {
		default = "%s"
	}
	resource "statuspage_component" "component_1" {
		page_id = "${var.pageid}"
		name = "${var.component_name}_component"
		description = "Test component 1"
		status = "operational"
	}
	resource "statuspage_component_group" "default" {
		page_id     = "${var.pageid}"
		name        = "${var.component_name}"
		description = "Acc. Tests"
		components  = ["${statuspage_component.component_1.id}"]
	}
	`, rand, pageID)
}

func testAccCheckComponentGroupConfigUpdated(rand int) string {
	return fmt.Sprintf(`
	variable "component_name" {
		default = "tf-testacc-component-group-%d"
	}
	variable "pageid" {
		default = "%s"
	}
	resource "statuspage_component" "component_1" {
		page_id = var.pageid
		name = "${var.component_name}_component"
		description = "Test component 1"
		status = "operational"
	}
	resource "statuspage_component" "component_2" {
		page_id = var.pageid
		name = "${var.component_name}_component"
		description = "Test component 2"
		status = "operational"
	}
	resource "statuspage_component_group" "default" {
		page_id     = var.pageid
		name        = var.component_name
		description = "Acc. Tests"
		components  = ["${statuspage_component.component_1.id}", "${statuspage_component.component_2.id}"]
	}
	`, rand, pageID)
}

func TestAccStatuspageComponentGroup_EnforceOrder(t *testing.T) {

	rid := acctest.RandIntRange(1, 99)

	resource.Test(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		Providers:    testAccProviders,
		CheckDestroy: testAccCheckStatuspageComponentGroupDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccCheckComponentGroupConfigOrdered(rid, true, "c1", "c2", "c3"),
				Check:  testAccCheckComponentGroupOrder("c1", "c2", "c3"),
			},
			{
				Config: testAccCheckComponentGroupConfigOrdered(rid, true, "c3", "c1", "c2"),
				Check:  testAccCheckComponentGroupOrder("c3", "c1", "c2"),
			},
			{
				// Without enforce_order, a different order must not produce a plan.
				Config: testAccCheckComponentGroupConfigOrdered(rid, false, "c3", "c1", "c2"),
				Check:  testAccCheckComponentGroupOrder("c3", "c1", "c2"),
			},
			{
				Config:   testAccCheckComponentGroupConfigOrdered(rid, false, "c2", "c3", "c1"),
				PlanOnly: true,
			},
		},
	})
}

func testAccCheckComponentGroupConfigOrdered(rand int, enforce bool, order ...string) string {
	refs := make([]string, len(order))
	for i, c := range order {
		refs[i] = fmt.Sprintf("statuspage_component.%s.id", c)
	}

	return fmt.Sprintf(`
	variable "component_name" {
		default = "tf-testacc-component-group-order-%d"
	}
	variable "pageid" {
		default = "%s"
	}
	resource "statuspage_component" "c1" {
		page_id = var.pageid
		name    = "${var.component_name}_c1"
	}
	resource "statuspage_component" "c2" {
		page_id = var.pageid
		name    = "${var.component_name}_c2"
	}
	resource "statuspage_component" "c3" {
		page_id = var.pageid
		name    = "${var.component_name}_c3"
	}
	resource "statuspage_component_group" "ordered" {
		page_id       = var.pageid
		name          = var.component_name
		enforce_order = %t
		components    = [%s]
	}
	`, rand, pageID, enforce, strings.Join(refs, ", "))
}

// testAccCheckComponentGroupOrder checks the order Statuspage itself reports
// for the group's components, not only what is in state.
func testAccCheckComponentGroupOrder(order ...string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		root := s.RootModule()
		group, ok := root.Resources["statuspage_component_group.ordered"]
		if !ok {
			return fmt.Errorf("component group not found in state")
		}

		want := make([]string, len(order))
		for i, c := range order {
			r, ok := root.Resources["statuspage_component."+c]
			if !ok {
				return fmt.Errorf("component %s not found in state", c)
			}
			want[i] = r.Primary.ID
		}

		conn := testAccProvider.Meta().(*ProviderConfiguration)
		resp, _, err := conn.StatuspageClientV1.ComponentGroupsAPI.GetPagesPageIdComponentGroupsId(conn.AuthV1, pageID, group.Primary.ID).Execute()
		if err != nil {
			return TranslateClientErrorDiag(err, "error retrieving component group")
		}

		if got := resp.GetComponents(); !equalStrings(got, want) {
			return fmt.Errorf("component order: want %v, got %v", want, got)
		}
		return nil
	}
}

func testAccCheckStatuspageComponentGroupDestroy(s *terraform.State) error {

	conn := testAccProvider.Meta().(*ProviderConfiguration)
	statuspageClientV1 := conn.StatuspageClientV1
	authV1 := conn.AuthV1

	for _, r := range s.RootModule().Resources {

		_, httpresp, err := statuspageClientV1.ComponentGroupsAPI.GetPagesPageIdComponentGroupsId(authV1, pageID, r.Primary.ID).Execute()
		if err != nil {
			if httpresp != nil && httpresp.StatusCode == 404 {
				continue
			}
			return TranslateClientErrorDiag(err, "error retrieving component group")
		}
		return fmt.Errorf("component group still exists")
	}
	return nil

}
