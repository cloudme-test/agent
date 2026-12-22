#!/bin/sh
set -e
# The one-line installer (install.sh) installs the same service, user and
# directories as this package, under /usr/local/bin and /etc/systemd/system. A
# package installed over such an installation would share them, and removing the
# package later would delete that installation's identity and user while its unit
# and program stay. So a first install (deb "install", rpm 1) is refused while the
# script installation is there; upgrades of the package are not affected.
case "$1" in
install | 1)
  if [ -e /usr/local/bin/cloudme-test-agent ] || [ -e /etc/systemd/system/cloudme-test.service ]; then
    echo "cloudme-test-agent: this machine has the agent from the install script" >&2
    echo "cloudme-test-agent: (/usr/local/bin/cloudme-test-agent, /etc/systemd/system/cloudme-test.service);" >&2
    echo "cloudme-test-agent: the package and the script install the same service, user and directories, so the package is not installed." >&2
    echo "cloudme-test-agent: remove the script installation first (this deletes its node identity; the package then needs a new install token):" >&2
    echo "cloudme-test-agent:   curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --uninstall" >&2
    exit 1
  fi
  ;;
esac
getent group cloudme-test >/dev/null || groupadd --system cloudme-test
getent passwd cloudme-test >/dev/null || useradd --system --gid cloudme-test --home-dir /var/lib/cloudme-test \
  --no-create-home --shell /usr/sbin/nologin --comment "Cloud.me Test agent" cloudme-test
exit 0
