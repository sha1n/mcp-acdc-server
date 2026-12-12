---
name: Billing API webhook retry policy
keywords: [billing-api, webhook, retry, backoff, idempotency]
description: Why payment webhooks retry with capped exponential backoff.
type: decision
status: stable
updated: 2025-03-10
---

# Billing API webhook retry policy

## Decision

Payment webhooks retry up to 6 times with exponential backoff capped at 10 minutes. Every delivery carries an idempotency key, so a receiver can drop a repeat.

## Rationale

A fixed 30-second interval overloaded receivers that were recovering from an outage. Backoff spreads the load; the cap keeps the last attempt within one hour of the first. See the [flaky test lesson](../../knowledge/debugging/flaky-tests.md) for how the overload was reproduced.
