---
page_title: "godaddy_domain_record Resource - terraform-provider-godaddy"
subcategory: "infrastructure"
description: |-
  
---

# godaddy_domain_record (Resource)

~> For new configurations use [`godaddy_dns_record`](dns_record.md). This resource replaces every
record of each type it configures, across the whole zone, on every apply: a record that is missing
from the configuration is deleted, and the plan does not show it. The two are compared on the
[`godaddy_dns_record`](dns_record.md#how-it-differs-from-godaddy_domain_record) page.

## Schema

### Required

- `domain` (String)

### Optional

- `addresses` (List of String) IP Addresses.
- `customer` (String) Customer ID (required if you are a reseller managing a domain purchased outside the scope of your reseller account).
- `nameservers` (List of String)
- `record` (Block Set) (see [below for nested schema](#nestedblock--record))

### Read-Only

- `id` (String) The ID of this resource.

<a id="nestedblock--record"></a>
### Nested Schema for `record`

Required:

- `data` (String)
- `name` (String)
- `type` (String)

Optional:

- `port` (Number)
- `priority` (Number)
- `protocol` (String)
- `service` (String)
- `ttl` (Number)
- `weight` (Number)
