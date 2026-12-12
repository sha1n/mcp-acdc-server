---
name: Diagnosing flaky tests
keywords: [flaky, tests, race, timing, ci]
description: Reproduce a flaky test under load before changing it.
type: lesson
status: stable
updated: 2025-02-03
---

# Diagnosing flaky tests

## Reproduce first

Run the test in a loop under CPU pressure before reading the code. A test that fails once in fifty runs locally fails for a reason that a retry hides.

## Common causes

- A fixed `sleep` that stands in for a condition. Poll for the condition instead.
- Shared state between tests that pass only in one order.
- A wall-clock assertion. Inject the clock.
