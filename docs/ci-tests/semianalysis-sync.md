# semianalysis-sync — CI test suite

## Purpose

This suite guards where `scripts/semianalysis_sync.py` gets its passport
cookie. Since S04 of mission openbao-secret-delivery the homelab unit runs it
under `bao-exec host/homelab/pi-semianalysis-cookie`, which puts the cookie in
`PI_SEMIANALYSIS_COOKIE`.

## What the suite covers

- The variable is read, and it wins over a leftover cookie file.
- Pairs split on `;` or newlines are joined with `; `, as before.
- An empty variable means no cookie; the file is not consulted.
- With the variable unset, the old file is the fallback; with neither, there
  is no cookie.
- Without a cookie the articles stream is skipped without a request, and the
  log line names the source (the variable or the file), never a value.
- The request carries the cookie from the variable, and no log line holds it.

## How to run

    python3 scripts/test-semianalysis-sync.py

## Runtime and SLA

About 0.1 s. No network (the fetch is replaced), no vault, temp dirs only.
Budget is 5 s.

## Coverage result

11/11 pass.

## Known gaps

- The HTTP fetch, the markdown conversion and the repair pass are not
  covered here.
- Whether the stored cookie is fresh (the 403) is a live check.
