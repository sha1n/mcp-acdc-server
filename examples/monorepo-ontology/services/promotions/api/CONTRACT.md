---
name: Promotions API
description: Public contract for evaluating discounts on a cart.
ontology:
  id: promotions-api
  type: contract
  owns:
    - services/promotions/api/**
  relations:
    depends_on: [logger]
---

# Promotions API

`POST /discounts/evaluate` takes priced cart lines and returns the discount lines that apply.

## Guarantees

Discount amounts are integer cents and never exceed the line price.
