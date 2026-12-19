---
name: "ADR 0002: Price Rounding at Checkout"
description: Round the order total once, at checkout.
ontology:
  id: adr-0002
  type: adr
  relations:
    governs: [checkout, pricing]
    supersedes: [adr-0001]
---

# ADR 0002: Price Rounding at Checkout

## Status

Accepted.

## Decision

Pricing returns exact integer-cent line prices and checkout rounds the order total once,
instead of rounding every line.
