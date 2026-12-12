---
name: Go error wrapping preference
keywords: [go, errors, wrapping, fmt.Errorf, sentinel]
description: Wrap errors with context at package boundaries; compare with errors.Is.
type: preference
status: stable
updated: 2025-01-15
---

# Go error wrapping preference

Wrap an error with `fmt.Errorf("...: %w", err)` when it crosses a package boundary, and name the operation that failed. Do not wrap inside a package: one layer of context per boundary keeps messages readable.

Compare against sentinel errors with `errors.Is`, never with `==`, so that wrapping does not break callers.
