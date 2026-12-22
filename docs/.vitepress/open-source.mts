// The open-source switch of the docs and of the public site. Opening the site to the public is a separate
// decision: this one stays false until the owner has confirmed that the agent is open-sourced (the public repository
// on GitHub and the public image on GHCR). While it is false no page of the docs or of the site shows those addresses or
// says that the agent is open source; scripts/check-open-source.ts fails the build output when one does.
// Read by .vitepress/config.mts (the <!-- open-source: on|off --> blocks of the pages, security.txt) and, in the
// private repository, by web/vite.config.ts (__CMT_OPEN_SOURCE__ of the site), e2e/web-pages.spec.ts and
// scripts/deploy/publish-docs.sh (which greps this exact line). Turning it on: once the public repository and the public
// image can be reached, change the line, then build and publish the site and the docs again.
export const OPEN_SOURCE: boolean = false
