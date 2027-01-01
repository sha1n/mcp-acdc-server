---
name: Pricing API
description: Public contract for querying item prices.
ontology:
  id: pricing-api
  type: contract
  owns:
    - services/pricing/api/**
  relations:
    depends_on: [logger]
---

# Pricing API

`GET /prices?sku=...` returns the list price of each requested SKU in integer cents.

## Compatibility

Fields are only ever added. Removing or renaming a field requires a new major version.
