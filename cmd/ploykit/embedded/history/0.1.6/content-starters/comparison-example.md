---
title: "Example: Manual workflow vs. an agent workflow"
slug: comparison-example
excerpt: "A starter comparison page showing how to structure Entry.Data rows, key facts and FAQs."
description: "Starter comparison page for the guides collection."
tags: [comparison, example]
lang: en
template: comparison
data:
  last_verified: "2026-12-01"
  columns: ["Manual workflow", "Agent workflow"]
  rows:
    - label: "Setup time"
      values: ["Minutes", "One API token"]
    - label: "Repeatable output"
      values: ["Depends on the operator", "Deterministic with a task contract"]
    - label: "Audit trail"
      values: ["Spreadsheet notes", "Structured task history"]
  key_facts:
    - label: "Best for"
      value: "Teams comparing a manual process with an agent-assisted flow"
    - "Facts on this page are dated and reviewed by an editor"
  faqs:
    - question: "Which option is cheaper?"
      answer: "It depends on volume; compare the published facts above before choosing."
    - question: "Are these numbers guaranteed?"
      answer: "The page states only verifiable facts and is updated when the facts change."
---

Use this starter as a template for a comparison page. Replace the rows, key
facts and FAQs with facts you can verify, and update `last_verified` whenever
you review the page.

Import it through `/api/content/guides/ingest` (or the admin content editor)
after adjusting the facts to your own product.
