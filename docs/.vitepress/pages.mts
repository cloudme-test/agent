// Sidebar of the documentation: its groups and the pages of each, in the order they show, with paths relative to a language's root
// (English at the root of the site, the others under their prefix). The labels are not here: they are the docs' own words, in
// docs-words.json (sidebar.sections by the group's id, sidebar.pages by the page's path) in each language, zh-TW generated from zh-CN by
// scripts/zhtw.ts as the docs' other words are, so none is written by hand. A language the registry marks as having docs needs a label for each
// group and page there: config.mts stops the build when one is missing, and the private repository's audit (e2e/audit/docs-audit.spec.ts)
// reads the sidebar against the file.
import { CLOSED_PAGES } from './switches.mts'

export interface Section {
  id: string
  pages: string[]
}

const all: Section[] = [
  { id: 'use', pages: ['guide/', 'guide/tools', 'guide/api-check', 'guide/assistants', 'guide/limits', 'guide/levels'] },
  { id: 'node', pages: ['nodes/install', 'nodes/macos', 'nodes/android', 'nodes/upgrades', 'nodes/rules', 'protocol'] },
  { id: 'api', pages: ['api/', 'api/reference', 'api/tests', 'api/nodes', 'api/monitors', 'api/account', 'api/community'] },
  { id: 'more', pages: ['faq', 'webmasters', 'privacy', 'security'] },
]
/** Without the pages that are not open to everybody yet (switches.mts). */
export const sections: Section[] = all.map((s) => ({ ...s, pages: s.pages.filter((p) => !CLOSED_PAGES.includes(p)) }))
