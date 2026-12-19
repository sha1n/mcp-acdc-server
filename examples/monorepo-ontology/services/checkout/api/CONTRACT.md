---
name: Checkout API
description: Public HTTP contract for placing orders.
ontology:
  id: checkout-api
  type: contract
  owns:
    - services/checkout/api/**
  relations:
    depends_on: [logger]
---

# Checkout API

`POST /orders` accepts a cart identifier and returns the placed order with its total in integer cents.

## Errors

- `409` when stock can no longer be reserved.
- `422` when the cart is empty.
