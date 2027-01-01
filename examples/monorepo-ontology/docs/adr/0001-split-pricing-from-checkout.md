---
name: "ADR 0001: Split Pricing from Checkout"
description: Move price computation out of the checkout service.
ontology:
  id: adr-0001
  type: adr
  relations:
    governs: [checkout, pricing]
---

# ADR 0001: Split Pricing from Checkout

## Status

Superseded by ADR 0002.

## Decision

Pricing moves into its own service; checkout calls it for every cart line and rounds each line.
