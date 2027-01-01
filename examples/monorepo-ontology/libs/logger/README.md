---
name: Logger Library
description: Structured logging shared by every service.
ontology:
  id: logger
  type: module
  utility_hub: true
  owns:
    - libs/logger/**
---

# Logger Library

A thin wrapper over structured logging. Every service depends on it, so it is marked as a utility hub
and ranked low when exploring an entity's neighborhood.
