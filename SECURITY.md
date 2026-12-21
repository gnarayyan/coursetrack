# Security policy

## Supported versions

Only the latest release receives security fixes.

## Reporting a vulnerability

Please **do not open a public issue** for security problems. Report them
privately through GitHub: go to the repository's **Security** tab and choose
**Report a vulnerability**. You'll get a reply within a week.

## Scope

coursetrack is a local, single-user app. By default `ct serve` listens on
`127.0.0.1` only. Serving on other addresses (`-addr 0.0.0.0:…`) exposes your
courses and lets anyone on that network add folders by path; this is
documented behaviour, not a vulnerability. Reports about cross-site requests,
escaping of file names, notes or course files, or path traversal outside an
added course folder are very welcome.
