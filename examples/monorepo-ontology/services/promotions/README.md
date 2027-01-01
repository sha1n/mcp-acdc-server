---
name: Promotions Service
description: Applies discount campaigns to priced carts.
ontology:
  id: promotions
  type: module
  owns:
    - services/promotions/**
  relations:
    depends_on: [pricing-api, logger]
    implements: [promotions-api]
---

# Promotions Service

The promotions service applies active discount campaigns to a priced cart. It reads list prices
through the pricing API and never changes them; it only adds discount lines.

## Campaigns

A campaign has a start, an end and a rule such as "10% off the second item".
