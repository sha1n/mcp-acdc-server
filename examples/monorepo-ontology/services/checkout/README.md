---
name: Checkout Service
description: Turns a cart into a placed order.
ontology:
  id: checkout
  type: module
  owns:
    - services/checkout/**
  relations:
    depends_on: [pricing, promotions-api, logger]
    implements: [checkout-api]
---

# Checkout Service

The checkout service turns a cart into a placed order. It asks the pricing module for line prices,
applies discounts through the promotions API and rounds the order total once, at checkout.

## Responsibilities

- Validate the cart and reserve stock.
- Compute the order total in integer cents.
- Emit an `order.placed` event.
