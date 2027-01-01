---
name: Pricing Service
description: Computes list prices for catalog items.
ontology:
  id: pricing
  type: module
  owns:
    - services/pricing/**
  relations:
    depends_on: [logger]
    implements: [pricing-api]
---

# Pricing Service

The pricing service computes the list price of each catalog item from its price book.
Prices are always integer cents; no floating point arithmetic is allowed.

## Price books

Each region has one active price book. A price book change takes effect on the next request.
