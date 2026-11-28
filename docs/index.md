---
page_title: "GoDaddy Provider"
subcategory: "infrastructure"
description: |-
  
---

# GoDaddy Provider

## Resources

- [`godaddy_dns_record`](resources/dns_record.md) manages the records of one type at one name. It
  writes with `PUT /v1/domains/{domain}/records/{type}/{name}`, so it can only change records of
  that type at that name. Use it for new configurations.
- [`godaddy_domain_nameservers`](resources/domain_nameservers.md) sets the nameservers a domain is
  delegated to, with `PATCH /v1/domains/{domain}`. It does not touch records, and destroying it
  sends nothing. It needs the `domains.nameserver:update` scope.
- [`godaddy_domain_record`](resources/domain_record.md) manages a whole zone. It writes with
  `PUT /v1/domains/{domain}/records/{type}`, which replaces every record of each type it
  configures, so any other record of those types is deleted on apply.

The two are compared request by request on the
[`godaddy_dns_record`](resources/dns_record.md#how-it-differs-from-godaddy_domain_record) page.

## Import

Every resource can import what already exists, including the records GoDaddy creates by default
on a new domain.

```bash
terraform import godaddy_dns_record.mx example.org/MX/@
terraform import godaddy_domain_nameservers.example example.org
terraform import godaddy_domain_record.zone example.org
```

The import ID of a `godaddy_dns_record` is `domain/type/name`; its page gives the form for
resellers. The import ID of a `godaddy_domain_nameservers` and of a `godaddy_domain_record` is the
domain name.

## Schema

### Optional

- **token** (String, Sensitive) GoDaddy Personal Access Token. Requires the `domains.domain:read` scope, the `domains.dns:update` scope to manage records, and the `domains.nameserver:update` scope to change nameservers. Read from `GODADDY_API_TOKEN` when unset. Takes precedence over `key`/`secret`.
- **key** (String, Sensitive, Deprecated) GoDaddy API Key. Read from `GODADDY_API_KEY` when unset. Use `token` instead.
- **secret** (String, Sensitive, Deprecated) GoDaddy API Secret. Read from `GODADDY_API_SECRET` when unset. Use `token` instead.
- **baseurl** (String) GoDaddy Base URL(defaults to production).
