---
page_title: "godaddy_domain_nameservers Resource - terraform-provider-godaddy"
subcategory: "infrastructure"
description: |-
  Sets the nameservers a GoDaddy domain is delegated to.
---

# godaddy_domain_nameservers (Resource)

Sets the nameservers a GoDaddy domain is delegated to. Use it to point a domain registered at
GoDaddy at a DNS host such as Amazon Route 53 or Cloudflare.

~> **This resource does not copy DNS records.** Once the nameservers change, resolvers ask the new
DNS host, and the records stored at GoDaddy are no longer served. Create the zone and its records
at the new host before you apply this resource.

## Example Usage

```terraform
resource "godaddy_domain_nameservers" "example" {
  domain      = "example.org"
  nameservers = ["ns-1.awsdns-01.org", "ns-2.awsdns-02.co.uk"]
}
```

With a hosted zone made in the same configuration:

```terraform
resource "aws_route53_zone" "example" {
  name = "example.org"
}

resource "godaddy_domain_nameservers" "example" {
  domain      = "example.org"
  nameservers = aws_route53_zone.example.name_servers
}
```

## Token scopes

The token needs `domains.domain:read` and `domains.nameserver:update`. It does not need
`domains.dns:update`, which is the scope for records.

A plan only reads, so a token without `domains.nameserver:update` can plan and then fail at apply.
GoDaddy answers a missing scope with HTTP 401, the same as an invalid token, so the error names
both causes.

## What each operation sends

| Operation | Requests |
|---|---|
| Create | `GET /v1/domains/{domain}`. If the nameservers differ: `PATCH /v1/domains/{domain}`, then `GET` until the change shows |
| Read | `GET /v1/domains/{domain}` |
| Update | `GET /v1/domains/{domain}`, then `PATCH /v1/domains/{domain}`, then `GET` until the change shows |
| Destroy | none |
| Import | `GET /v1/domains/{domain}` |

No request goes to a records path.

## Things to know

- **Create changes the domain.** Every domain already has nameservers, so there is nothing to
  refuse: create replaces them with the ones in the configuration. The plan shows the new values.
  The old ones are kept in `previous_nameservers`.
- **Destroy changes nothing.** There is no such thing as a domain without nameservers, and putting
  the old ones back on destroy could take a working domain offline. Destroy removes the resource
  from state and warns with the nameservers that stay in place and the ones in
  `previous_nameservers`. To go back, set `nameservers` to the values in `previous_nameservers`
  and apply, before you destroy the resource.
- **`previous_nameservers` is for going back by hand.** It holds the nameservers found when the
  resource was created and never changes afterwards. It is empty after an import. Replacing the
  resource, for example by changing `domain` or `customer`, records it again. When create finds
  the domain already on the nameservers in the configuration, it equals `nameservers`.
- **A warning when the nameservers are not GoDaddy's.** Create and update warn when none of the
  nameservers ends in `domaincontrol.com`, because the records held at GoDaddy are then no longer
  served. When you are moving DNS to another host, that is what you asked for.
- **An apply takes 20 to 30 seconds, and up to two minutes.** GoDaddy accepts a change at once and
  shows it in its own answers 10 to 20 seconds later. The provider reads every 10 seconds until it
  sees the change, at most 12 times. If it does not see it, the apply still succeeds, with a
  warning: GoDaddy accepted the change. The next plan shows whether it has become visible.
- **Nothing is sent when the nameservers are already right.** A create whose nameservers are the
  ones the domain already has sends no change and does not wait. An update always sends its
  change.
- **GoDaddy can refuse.** It refuses fewer than two nameservers, a hostname whose top-level domain
  does not exist, and domains that are not eligible for a change. The error carries GoDaddy's
  message. Whether GoDaddy checks that a nameserver exists or serves the zone is not known.
- **Another run, or the console.** Two resources for one domain in one configuration are applied
  one after the other. A change made by another Terraform run or in GoDaddy's console is not
  guarded against; the next plan shows it as a difference.
- **The registry takes longer.** This resource waits for GoDaddy's API to show the change. The
  registry and resolvers follow later, on their own schedule.
- **Do not also set `nameservers` on `godaddy_domain_record`** for the same domain. The two would
  undo each other.
- **HTTPS only.** The resource refuses to send the token to a `baseurl` that is not HTTPS, unless
  it points at this machine.

## Values must be written in canonical form

Write `domain` and each nameserver in lower case with no trailing dot. A value in another form is
rejected at plan time, or at apply time when the value is not known until then, and the message
gives the form to use. GoDaddy returns nameservers in either case and in any order; the provider
compares them without regard to either.

Some DNS hosts return their nameservers with a trailing dot. Remove it in the configuration:

```terraform
nameservers = [for ns in google_dns_managed_zone.example.name_servers : lower(trimsuffix(ns, "."))]
```

## Import

The import ID is the domain. For a reseller it is `customer/domain`.

```bash
terraform import godaddy_domain_nameservers.example example.org
tofu import godaddy_domain_nameservers.example example.org

terraform import godaddy_domain_nameservers.example 1234/example.org
```

## Schema

### Required

- `domain` (String) The registered domain name, in lower case, such as `example.org`. Changing it replaces the resource.
- `nameservers` (Set of String) The hostnames of the nameservers, at least two, in lower case with no trailing dot.

### Optional

- `customer` (String) Shopper ID, for resellers managing a domain bought outside their own account. Changing it replaces the resource.

### Read-Only

- `id` (String) The domain name.
- `previous_nameservers` (Set of String) The nameservers the domain had when this resource was created, for putting them back by hand. It never changes afterwards, and is empty after an import.
