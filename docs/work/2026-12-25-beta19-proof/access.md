# Proof for 19 January, part A: access, writes, sync, training

Brief: head architect, 25 Dec 2026. Read from `origin/main` e2f59c04. Branch `test/beta19-access`.
Scope: sections 1 (access, consent, isolation), 2 (sync, offline retries, write-route idempotency), 5 (strength
training), state lines 7–13. The numbers (sleep, recovery, strain, nutrition, hydration) are part B, not here.

Proof classes: `test` (ran green in this session), `code` (read), `docs` (only documented), `prod: owner`.

Status: skeleton, filled in as the audit lands.

## 1. Access, consent, isolation

| Function | Contract (API.md section) | Handler (file:line) | Switch and policy gate | Open to testers today? | Proof | Gap | Who acts |
|---|---|---|---|---|---|---|---|

## 2. Sync and offline retries

| Function | Contract (API.md section) | Handler (file:line) | Switch and policy gate | Open to testers today? | Proof | Gap | Who acts |
|---|---|---|---|---|---|---|---|

### Write routes: repeat, changed body, reading the outcome

| Route | Identity | Same identity, same body | Same identity, changed body | Reading the outcome after an unclear answer | Proof |
|---|---|---|---|---|---|

## 5. Strength training and activities

| Function | Contract (API.md section) | Handler (file:line) | Switch and policy gate | Open to testers today? | Proof | Gap | Who acts |
|---|---|---|---|---|---|---|---|

## 7–13. State lines

| Function | Contract (API.md section) | Handler (file:line) | Switch and policy gate | Open to testers today? | Proof | Gap | Who acts |
|---|---|---|---|---|---|---|---|

## Contradictions between API.md and the code

## Defects

## Tasks left for iOS
