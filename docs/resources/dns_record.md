---
page_title: "godaddy_dns_record Resource - terraform-provider-godaddy"
subcategory: "infrastructure"
description: |-
  Manages every DNS record of one type at one name in a GoDaddy domain.
---

# godaddy_dns_record (Resource)

Manages every DNS record of one type at one name in a GoDaddy domain: for example, all MX records
at `@`, or the A records at `www`. It reads and writes that type and name only. Records of other
types, or at other names, are never changed.

Every record of that type at that name belongs to the resource. One that is not in the
configuration is removed on the next apply.

## Example Usage

```terraform
resource "godaddy_dns_record" "www" {
  domain = "example.org"
  type   = "A"
  name   = "www"
  ttl    = 600

  record {
    data = "192.0.2.10"
  }
  record {
    data = "192.0.2.11"
  }
}

resource "godaddy_dns_record" "mx" {
  domain = "example.org"
  type   = "MX"
  name   = "@"

  record {
    data     = "mx1.example.net"
    priority = 10
  }
  record {
    data     = "mx2.example.net"
    priority = 20
  }
}

resource "godaddy_dns_record" "caa" {
  domain = "example.org"
  type   = "CAA"
  name   = "@"

  record {
    data  = "letsencrypt.org"
    flags = 0
    tag   = "issue"
  }
}

resource "godaddy_dns_record" "sip" {
  domain = "example.org"
  type   = "SRV"
  name   = "@"

  record {
    data     = "sip.example.net"
    priority = 1
    weight   = 0
    port     = 5060
    service  = "_sip"
    protocol = "_tcp"
  }
}
```

## How it differs from godaddy_domain_record

The two resources call different GoDaddy endpoints. `godaddy_domain_record` writes with the
type-wide endpoint, which replaces every record of a type across the zone. `godaddy_dns_record`
writes with the per-name endpoint, which replaces the records of one type at one name.

| | `godaddy_domain_record` | `godaddy_dns_record` |
|---|---|---|
| Write on apply | `PUT /v1/domains/{domain}/records/{type}`, once for each of A, AAAA, CNAME, MX, SRV and TXT, on every apply | one `PUT /v1/domains/{domain}/records/{type}/{name}` |
| What the write replaces | for each type the configuration has a record of, every record of that type at every name; a type it has none of is sent an empty list, which GoDaddy ignored when measured | the records of that type at that name |
| Before create | nothing is read | the group is read; if it has records, create fails and prints the import command |
| Destroy | every CNAME in the zone is replaced by two defaults (GoDaddy's own `_domainconnect` record was seen to survive) | one `DELETE` on the same path |
| Changing `domain` or `customer` | the same resource is pointed at another zone | the resource is replaced |
| A value GoDaddy will refuse | found during apply, after other types have been written | most are found at plan time, before any request; one GoDaddy still refuses fails that single write and changes nothing |

So with `godaddy_domain_record`, a configuration that declares one A record deletes every other A
record in the zone, and the plan does not show it. `godaddy_dns_record` has no code that writes
outside its own type and name. Its tests run against a fake GoDaddy that holds unrelated records,
and fail on any request outside that path.

The behaviour of `godaddy_domain_record` described here was measured against GoDaddy on
2026-11-27. The requests and responses are in
[GoDaddy API behaviour](https://github.com/jeffbeard/terraform-provider-godaddy/blob/main/docs/godaddy-api-behaviour.md).

## Records that already exist

Create fails if GoDaddy already has records of this type at this name. Nothing is overwritten.
Import the group, then change the configuration until the plan shows what you intend.

A new GoDaddy domain comes with default records: an A record at `@`, and CNAME records at `www`
and `_domainconnect`. To manage any of them, import it first.

## Import

The import ID is `domain/type/name`:

```bash
terraform import godaddy_dns_record.mx example.org/MX/@
tofu import godaddy_dns_record.mx example.org/MX/@
```

Resellers who set `customer` put it first, as `customer/domain/type/name`:

```bash
terraform import godaddy_dns_record.mx 1234/example.org/MX/@
```

If you import with the three-part ID and add `customer` to the configuration afterwards, Terraform
plans a replace, which deletes the records and creates them again. The plan shows a warning when
that is the cause.

## Values must be written in canonical form

The provider does not rewrite what you configure. A value in another form is rejected at plan
time, and the error shows the form to use.

- `domain`, `name`, and the `data` of `CNAME`, `MX` and `SRV` records: lower case, no trailing dot.
  `@` means the domain itself, as a name and as `CNAME`, `MX` or `SRV` data.
- `type`: upper case.
- `AAAA` data: the shortest form, in lower case, such as `2001:db8::1`.
- `TXT` and `CAA` data: sent and compared exactly as written.

Each field of a `record` block is either required or not allowed, depending on the type:

| Type | Fields besides `data` |
|---|---|
| `A`, `AAAA`, `CNAME`, `TXT` | none |
| `MX` | `priority` |
| `SRV` | `priority`, `weight`, `port`, `service`, `protocol` |
| `CAA` | `flags`, `tag` |

`NS` and `SOA` are not supported: GoDaddy has no call that deletes them by name.

## SRV

GoDaddy writes and deletes all SRV records at a name together, whatever their service and
protocol. One `godaddy_dns_record` of type `SRV` therefore manages every SRV record at its `name`,
and each `record` block carries its own `service` and `protocol`. Set `name` to the host part, or
to `@`; do not put `_service._protocol` in it.

## Renaming a resource

Renaming a `godaddy_dns_record` block makes Terraform plan a delete of the old address and a
create of the new one, for the same records, in no fixed order. Add a `moved` block so that
nothing is deleted:

```terraform
moved {
  from = godaddy_dns_record.old_name
  to   = godaddy_dns_record.new_name
}
```

## Things to know

- **Plan time.** Each resource is read with its own request, and the provider sends one request a
  second to stay inside GoDaddy's limit. A configuration with 100 of these resources takes about
  100 seconds to plan.
- **Token scopes.** Reading needs `domains.domain:read`. Creating, changing and deleting need
  `domains.dns:update` as well.
- **Nameservers elsewhere.** If the domain's nameservers are not GoDaddy's, GoDaddy still stores
  these records but no resolver sees them. The resource works as usual and adds a warning.
- **TTL.** A group has one TTL, at least 600. If the records at GoDaddy have different TTLs, state
  holds the lowest and a warning lists them.
- **Changes made elsewhere.** Create reads the group and then writes it; a record added in
  GoDaddy's console, or by another Terraform run, between those two requests is overwritten.
  Update writes the whole group and destroy deletes it, so a record added at this type and name
  since the last plan is removed by either.
- **`baseurl`.** This resource refuses to run when the provider's `baseurl` is not HTTPS, unless it
  points at this machine.

## Schema

### Required

- `domain` (String) The registered domain name, in lower case, such as `example.org`. Changing it replaces the resource.
- `name` (String) The record name relative to the domain, in lower case with no trailing dot. `@` is the domain itself. Changing it replaces the resource.
- `type` (String) The record type, in upper case: `A`, `AAAA`, `CAA`, `CNAME`, `MX`, `SRV` or `TXT`. Changing it replaces the resource.

### Optional

- `customer` (String) Shopper ID, for resellers managing a domain bought outside their own account. Changing it replaces the resource.
- `record` (Block Set) One record. At least one is required. (see [below for nested schema](#nestedblock--record))
- `ttl` (Number) Time to live in seconds, shared by every record in the group. At least 600. Defaults to 3600.

### Read-Only

- `id` (String) `domain/type/name`.

<a id="nestedblock--record"></a>
### Nested Schema for `record`

Required:

- `data` (String) The value: an address for `A` and `AAAA`, a hostname for `CNAME`, `MX` and `SRV`, the text for `TXT`, the value alone for `CAA`.

Optional:

- `flags` (Number) Required for `CAA`, 0 to 255. Not allowed on other types.
- `port` (Number) Required for `SRV`. Not allowed on other types.
- `priority` (Number) Required for `MX` and `SRV`. Not allowed on other types.
- `protocol` (String) Required for `SRV`, such as `_tcp`. Not allowed on other types.
- `service` (String) Required for `SRV`, such as `_sip`. Not allowed on other types.
- `tag` (String) Required for `CAA`, such as `issue` or `issuewild`. Not allowed on other types.
- `weight` (Number) Required for `SRV`. Not allowed on other types.
