# 1. Record architecture decisions

Date: 2026-12-05
Status: Accepted

## Context

Tuplekit is built by one maintainer, often in separate sessions, and should
stay open to contributors. Reasons for decisions get lost if they live only in
chat logs or commit messages.

## Decision

Decisions that affect the structure, the security model or the dependencies
are recorded as short Markdown files in `docs/adr/`, numbered in order. The
approved project plan in `docs/PLAN.md` stays the source for scope and order.

## Consequences

A new contributor can read why something is the way it is. Changing an earlier
decision means writing a new record instead of editing the old one.
