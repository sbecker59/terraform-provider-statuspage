resource "statuspage_component" "api" {
  page_id     = "my_page_id"
  name        = "API"
  description = "Core API availability"
  status      = "operational"
}

resource "statuspage_component" "dashboard" {
  page_id     = "my_page_id"
  name        = "Dashboard"
  description = "Web dashboard availability"
  status      = "operational"
}

resource "statuspage_component_group" "my_group" {
  page_id     = "my_page_id"
  name        = "My Product"
  description = "All components belonging to My Product"

  # Display the components in the order of the list below.
  enforce_order = true
  components = [
    statuspage_component.api.id,
    statuspage_component.dashboard.id,
  ]
}