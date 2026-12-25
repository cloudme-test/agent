// Whether the docs have the API check. The tool opens to some accounts first: until it is open to everybody its page (guide/api-check) is in no build
// and no sidebar, the passages about it on other pages (the <!-- api-check: on|off --> blocks, open-source-blocks.mts) are left out, and the API
// reference is made without it (scripts/api-check-spec.mjs). Turning it on: change the line, run `pnpm run gen`, then build and publish the docs.
export const API_CHECK: boolean = false
