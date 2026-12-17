---
title: "Example: An alternative to a spreadsheet checklist"
slug: alternative-example
excerpt: "A starter alternative page using Entry.Data for an overview, comparison rows, fit lists and FAQs."
description: "Starter alternative page for the guides collection."
tags: [alternative, example]
lang: en
template: alternative
data:
  last_verified: "2026-12-01"
  alternative_to: "Spreadsheet checklist"
  summary: "A browser-based workflow for repeatable checks without maintaining a shared spreadsheet."
  columns: ["This site", "Spreadsheet checklist"]
  rows:
    - label: "Access"
      values: ["Open in the browser, no install", "Requires a shared file and permissions"]
    - label: "Versioning"
      values: ["Published guides are dated", "Manual copy naming"]
  best_for:
    - "One-off tasks that should stay on the device"
    - "Teams that want a single public reference page"
  considerations:
    - "No account sync between devices"
    - "Not a replacement for a full audit platform"
  key_facts:
    - label: "Pricing"
      value: "The public tool is free"
    - "Reviewed on a schedule and dated with last_verified"
  faqs:
    - question: "Can I still use a spreadsheet?"
      answer: "Yes. This page lists where a spreadsheet is a better fit under Considerations."
    - question: "How is the page kept current?"
      answer: "An editor reviews the facts and updates the last_verified date."
---

Use this starter as a template for an alternative page. Keep claims concrete
and link to supporting evidence; avoid invented ratings, review counts or user
numbers.

Import it through `/api/content/guides/ingest` (or the admin content editor)
after adjusting the facts to your own product.
