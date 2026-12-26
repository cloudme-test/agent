// The ids the headings of a page had before they were fixed, by page and by the id each has now: the English ones, and the Chinese ones of the tools
// page, which every language's page answers to. Links to them are out there (bookmarks, other sites, the module of Android phones). config.mts puts them into the headings;
// scripts/check-anchors.ts looks for them in the built pages. Never take one out.
export const OLD_IDS: Readonly<Record<string, Readonly<Record<string, readonly string[]>>>> = {
  'guide/tools': {
    'encrypted-dns': ['加密-dns'],
    'tls-check': ['tls-检测', 'tls-检查', 'tls-偵測', 'tls-檢查'],
  },
  'nodes/install': {
    linux: ['linux-systemd'],
    packages: ['package-repositories-deb-rpm'],
    compose: ['docker-compose'],
    podman: ['podman-rootful'],
    merlin: ['asuswrt-merlin'],
    android: ['android-phones-rooted', 'known-issues-android'],
  },
  'nodes/rules': {
    trial: ['joining-and-the-trial'],
  },
}
