---
name: Prices Are Integer Cents
description: Every monetary amount is an integer number of cents.
ontology:
  id: price-is-integer-cents
  type: invariant
  relations:
    constrains: [pricing, checkout]
---

# Prices Are Integer Cents

Every monetary amount crossing a module boundary is an integer number of cents.
Floating point amounts are rejected at the API edge.
