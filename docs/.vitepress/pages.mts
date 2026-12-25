// Sidebar of the documentation: its groups and the pages of each, in the order they show, with paths relative to a language's root
// (English at the root of the site, the others under their prefix). The labels are not here: they are the docs' own words, in
// docs-words.json (sidebar.sections by the group's id, sidebar.pages by the page's path) in each language, zh-TW generated from zh-CN by
// scripts/zhtw.ts as the docs' other words are, so none is written by hand. A language the registry marks as having docs needs a label for each
// group and page there: config.mts stops the build when one is missing, and the private repository's audit (e2e/audit/docs-audit.spec.ts)
// reads the sidebar against the file.
import { API_CHECK } from './api-check.mts'

export interface Section {
  id: string
  pages: string[]
}

export const sections: Section[] = [
  { id: 'use', pages: ['guide/', 'guide/tools', ...(API_CHECK ? ['guide/api-check'] : []), 'guide/limits', 'guide/levels'] },
  { id: 'node', pages: ['nodes/install', 'nodes/android', 'nodes/upgrades', 'nodes/rules', 'protocol'] },
  { id: 'api', pages: ['api/', 'api/reference', 'api/tests', 'api/nodes', 'api/monitors', 'api/account', 'api/community'] },
  { id: 'more', pages: ['faq', 'webmasters', 'privacy', 'security'] },
]
