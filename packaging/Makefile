# Agent packaging and platform tests. Runs inside the cmt-ci-pkg
# container on a CI host via scripts/ci/remote-pkg.sh (cwd = agent/packaging,
# repo at /src). Everything under $(DIST) is a test artifact (test builds with
# cmt_testkey, throwaway keys) and must never be published.
SHELL := /bin/bash
SRC   ?= /src
DIST  ?= $(SRC)/dist
# The test versions: T1 is the first version (the one installed), T2 the upgrade
# version, T3 a version the fake center rejects (automatic rollback).
T1    ?= v0.1.0
T2    ?= v0.2.0
T3    ?= v0.3.0
KEYS   = $(DIST)/test-keys
# Tools built with -trimpath (cmt-fakecenter, cmt-owrt-harness) find the
# protocol schemas through this variable (proto/schemacheck).
export CMT_SCHEMA_DIR = $(SRC)/agent/proto/schema
.PHONY: build check-build check-arches tools keys

# Drift check: arches.txt must list the same builds as the release matrix
# (cmt-release targets). The module graph of the whole workspace is
# used, so this runs from the repository root. The release tool is not part of
# the published agent repository: there the check is skipped (the published
# arches.txt is the one the release was built with).
check-arches:
	@if [ ! -d $(SRC)/server/cmd/cmt-release ]; then \
	  echo "check-arches: skipped (no release tool $(SRC)/server/cmd/cmt-release in this repository)"; exit 0; fi; \
	t=$$(mktemp) && trap 'rm -f "$$t"' EXIT \
	  && (cd $(SRC) && go run ./server/cmd/cmt-release targets) > "$$t" \
	  && ./test/check-arches.sh "$$t"

$(KEYS)/release.pub:
	mkdir -p $(KEYS)
	cd .. && go run ./tools/cmt-fakecenter keygen -out $(KEYS)

keys: $(KEYS)/release.pub

build: check-arches keys
	for v in $(T1) $(T2) $(T3); do ./build.sh $$v $(DIST) "$$(cat $(KEYS)/release.pub)" || exit 1; done
	./test/write-manifest.sh $(DIST) $(T1) stable

check-build: check-arches build
	./test/check-build.sh $(DIST) $(T1)

tools:
	mkdir -p $(DIST)/tools
	cd .. && CGO_ENABLED=0 go build -trimpath -o $(DIST)/tools/cmt-fakecenter ./tools/cmt-fakecenter

# What the test builds and the fake center provide: the test builds, the manifest, the fake
# center (keygen works, serve refuses to start without CMT_SCHEMA_DIR).
.PHONY: verify-build
verify-build: check-build tools
	d=$$(mktemp -d) && trap 'rm -rf "$$d"' EXIT && $(DIST)/tools/cmt-fakecenter keygen -out "$$d/keys" && test -s "$$d/keys/release.pub"
	CMT_SCHEMA_DIR= $(DIST)/tools/cmt-fakecenter serve -control 127.0.0.1:0; test $$? = 2
	test -s $(DIST)/dl/agent/stable.txt && grep -q '^openwrt mipsle_softfloat ' $(DIST)/dl/agent/stable.txt

# The five main architectures against the fake center: version output,
# registration, WSS session, hello arch/platform, one DNS task answered with a
# result_ack, no contract violation. amd64 runs natively, the rest under
# qemu-user (no binfmt).
.PHONY: smoke-user
smoke-user: build tools
	./test/smoke-user.sh $(DIST) $(T1)

# The deb and rpm of the main server architectures, packed the way the release
# build packs them: nfpm runs at the repository root and sees only the three
# variables nfpm.yaml names. canonical-arch:deb-arch:rpm-arch (the release build
# makes all six server architectures).
LINUX_PKG_ARCHES = amd64:amd64:x86_64 arm64:arm64:aarch64 armv7:armhf:armv7hl
.PHONY: linux-pkg
linux-pkg: build
	mkdir -p $(DIST)/build && rm -rf $(DIST)/pkg && mkdir -p $(DIST)/pkg/deb $(DIST)/pkg/rpm
	# systemd-analyze verify wants the ExecStart program to exist (this container is thrown away)
	install -m 0755 $(DIST)/dl/agent/$(T1)/cloudme-test-agent-$(T1)-server-amd64 /usr/bin/cloudme-test-agent
	systemd-analyze verify --man=no linux/cloudme-test.service > $(DIST)/build/verify.log 2>&1 || true
	cat $(DIST)/build/verify.log
	! grep -q 'cloudme-test.service:' $(DIST)/build/verify.log
	shellcheck -s sh linux/scripts/*.sh
	shellcheck -s sh install.sh test/fake-systemctl
	# The one call of main is the last line, in braces (a download cut early runs nothing).
	test "$$(tail -n 1 install.sh)" = '{ main "$$@"; }'
	test "$$(grep -c 'main "\$$@"' install.sh)" = 1
	./test/check-embedded.sh
	# What the release build relies on in nfpm.yaml: the three variables, the binary's
	# dst, and no path outside what its offline signing step has.
	test "$$(grep -cE '\$$\{CMT_(VERSION|PKG_ARCH|BIN)\}' nfpm.yaml)" -ge 3
	grep -qE '^ +dst: /usr/bin/cloudme-test-agent$$' nfpm.yaml
	! sed -n -E 's/^ *(- )?(src|preinstall|postinstall|preremove|postremove): *//p' nfpm.yaml \
	  | grep -vxE '\$$\{CMT_BIN\}|agent/(packaging|luci)/[^ ]+|agent/(LICENSE|NOTICE|THIRD_PARTY_NOTICES)|agent/README\.md' | grep .
	for t in $(LINUX_PKG_ARCHES); do \
	  a=$${t%%:*}; r=$${t#*:}; d=$${r%%:*}; p=$${r#*:}; \
	  for pair in deb:$$d rpm:$$p; do \
	    fmt=$${pair%%:*}; n=$${pair#*:}; \
	    (cd $(SRC) && CMT_VERSION=$(T1:v%=%) CMT_PKG_ARCH=$$n \
	      CMT_BIN=$(DIST)/dl/agent/$(T1)/cloudme-test-agent-$(T1)-server-$$a \
	      nfpm pkg --config agent/packaging/nfpm.yaml --packager $$fmt --target $(DIST)/pkg/$$fmt/) || exit 1; \
	  done; \
	done
	ls -l $(DIST)/pkg/deb $(DIST)/pkg/rpm

# OpenWrt package sources and test feeds (no OpenWrt SDK). The sources are checked
# statically (check-openwrt-sources.sh); what they do is run against stubs: the init
# script's start_service (check-init.sh), the maintainer scripts (check-scripts.sh)
# and the RAM variant's downloader (check-fetch.sh, which also runs the release key chain's shared
# vectors through test/in-fetch-chain.sh; host-fetch-owrt and test-openwrt-fetch-chain run that
# runner with the OpenWrt releases' own tools).
.PHONY: check-feeds openwrt-sources
check-feeds:
	./test/check-feeds.sh $(DIST) $(T1)
openwrt-sources:
	./test/check-openwrt-sources.sh
	sh -n test/in-fetch-chain.sh && shellcheck -s sh test/in-fetch-chain.sh
	sh -n test/fetch-chain-verdict.sh && shellcheck -s sh test/fetch-chain-verdict.sh
	for f in test/host-fetch-owrt.sh test/openwrt-fetch-all.sh; do bash -n $$f && shellcheck $$f || exit 1; done
	# host-fetch-owrt runs in the root file systems host-luci-owrt does
	diff <(grep -o 'x86_64-[0-9.]*@sha256:[0-9a-f]*' test/host-luci-owrt.sh) <(grep -o 'x86_64-[0-9.]*@sha256:[0-9a-f]*' test/host-fetch-owrt.sh)
	./test/check-init.sh
	./test/check-scripts.sh
	./test/check-fetch.sh

# OpenWrt feeds of the first version (T1, a TEST build), generated with the release tool's
# `cmt-release openwrt` (no OpenWrt SDK). Packages is signed with a throwaway
# usign key and packages.adb with a throwaway EC key; the public halves are
# published under $(DIST)/dl/keys/ with the file names of the release feeds.
# Never publish any of it.
# cmt-release refuses an output directory that is not empty, so the feeds are
# built into a fresh $(DIST)/build/feeds and then replace $(DIST)/dl/openwrt/ipk
# and apk. Nothing else in $(DIST)/dl/openwrt is touched (the installer copy
# openwrt/install.sh is written by another target).
# The RAM variant checks the release signature of what it downloads with the key it ships:
# the test feeds carry a copy of it with the throwaway test release key instead (the test
# builds trust that key, and the fake center signs with it).
OWRT_TMP_TEST = $(DIST)/build/openwrt-tmp-test
OWRT_EXTRA = $(OWRT_TMP_TEST),$(SRC)/agent/luci/luci-app-cloudme-test
.PHONY: repo-keys cmt-release openwrt-feeds

$(KEYS)/opkg-usign.sec:
	mkdir -p $(KEYS)
	signify-openbsd -G -n -c "cloudme-test CI test key (never publish)" -p $(KEYS)/opkg-usign.pub -s $(KEYS)/opkg-usign.sec

$(KEYS)/apk-ec.pem:
	mkdir -p $(KEYS)
	openssl ecparam -name prime256v1 -genkey -noout -out $(KEYS)/apk-ec.pem
	openssl ec -in $(KEYS)/apk-ec.pem -pubout -out $(KEYS)/apk-ec.pub.pem 2>/dev/null

repo-keys: $(KEYS)/opkg-usign.sec $(KEYS)/apk-ec.pem
	rm -rf $(DIST)/dl/keys/opkg && mkdir -p $(DIST)/dl/keys/opkg
	cp $(KEYS)/opkg-usign.pub $(DIST)/dl/keys/cloudme-test-opkg.pub
	fp=$$(sed -n 2p $(KEYS)/opkg-usign.pub | base64 -d | od -An -tx1 -j2 -N8 | tr -d ' \n'); \
	  [ $${#fp} = 16 ] && cp $(KEYS)/opkg-usign.pub $(DIST)/dl/keys/opkg/$$fp
	cp $(KEYS)/apk-ec.pub.pem $(DIST)/dl/keys/cloudme-test-apk.pem

# Built from the repository root (the workspace), like check-arches. The release tool is
# not part of the published agent repository: the feeds can not be built there.
cmt-release:
	@[ -d $(SRC)/server/cmd/cmt-release ] || { echo "cmt-release: the release tool $(SRC)/server/cmd/cmt-release is not in this repository; the OpenWrt feeds are built by the release pipeline"; exit 1; }
	apk --version | grep -q '^apk-tools 3' || { echo "apk-tools v3 is required for the 25.12 feeds"; exit 1; }
	mkdir -p $(DIST)/tools
	cd $(SRC) && CGO_ENABLED=0 go build -trimpath -o $(DIST)/tools/cmt-release ./server/cmd/cmt-release

openwrt-feeds: build cmt-release repo-keys openwrt-sources luci-check
	rm -rf $(DIST)/build/feeds $(OWRT_TMP_TEST) && mkdir -p $(DIST)/build
	cp -a openwrt-tmp $(OWRT_TMP_TEST)
	grep -qxF "$$(tr -d '[:space:]' < ../keys/release-ed25519.pub)" $(OWRT_TMP_TEST)/root/usr/share/cloudme-test/release-ed25519.pub
	cp $(KEYS)/release.pub $(OWRT_TMP_TEST)/root/usr/share/cloudme-test/release-ed25519.pub
	$(DIST)/tools/cmt-release openwrt -version $(T1) -bin $(DIST)/dl/agent/$(T1) \
	  -agent $(SRC)/agent/packaging/openwrt -extra $(OWRT_EXTRA) \
	  -out $(DIST)/build/feeds -apk-key $(KEYS)/apk-ec.pem -mtime 1700000000
	for p in $(DIST)/build/feeds/ipk/*/Packages; do \
	  signify-openbsd -S -s $(KEYS)/opkg-usign.sec -m $$p -x $$p.sig || exit 1; \
	done
	mkdir -p $(DIST)/dl/openwrt
	rm -rf $(DIST)/dl/openwrt/ipk $(DIST)/dl/openwrt/apk
	mv $(DIST)/build/feeds/ipk $(DIST)/build/feeds/apk $(DIST)/dl/openwrt/
	rmdir $(DIST)/build/feeds
	./test/check-feeds.sh $(DIST) $(T1)
	# The same feeds with the packages of the upgrade version (T2), for the package
	# upgrade of the QEMU test: the harness serves them in place of those of the first version.
	# Kept out of $(DIST)/dl, signed with the same keys.
	rm -rf $(DIST)/build/feeds-up
	$(DIST)/tools/cmt-release openwrt -version $(T2) -bin $(DIST)/dl/agent/$(T2) \
	  -agent $(SRC)/agent/packaging/openwrt -extra $(OWRT_EXTRA) \
	  -out $(DIST)/build/feeds-up -apk-key $(KEYS)/apk-ec.pem -mtime 1700000000
	for p in $(DIST)/build/feeds-up/ipk/*/Packages; do \
	  signify-openbsd -S -s $(KEYS)/opkg-usign.sec -m $$p -x $$p.sig || exit 1; \
	done
	./test/check-feeds-up.sh $(DIST) $(T2)

# The LuCI settings and status page (a package of its own, only depends on luci-base):
# static checks of its view, menu entry, access rights and post-install script. What
# the page does in a browser is not tested here. The rpcd plugin runs against stubs here
# (check-luci-rpc.sh); host-luci-owrt runs its status method in the official OpenWrt root
# file systems of 21.02 to 25.12 (their own BusyBox and jshn, with and without setsid).
LUCI = $(SRC)/agent/luci/luci-app-cloudme-test
.PHONY: luci-check
luci-check:
	node test/luci-check.cjs $(LUCI)/root/www/luci-static/resources/view/cloudme-test/settings.js \
	  openwrt/root/etc/init.d/cloudme-test ../runtime/agent/status.go ../runtime/settings/settings.go ../proto/kinds.go \
	  $(LUCI)/root/usr/libexec/rpcd/luci.cloudme-test
	jq -e '.name == "luci-app-cloudme-test" and .depends == ["luci-base"] and (has("binary") | not)' $(LUCI)/package.json
	jq -e '.maintainer == "Cloud.me Test <support@cloud.me>" and (has("conflicts") | not)' $(LUCI)/package.json
	jq -e '."admin/services/cloudme-test".action.path == "cloudme-test/settings"' $(LUCI)/root/usr/share/luci/menu.d/luci-app-cloudme-test.json
	# Nothing broader than the page needs: reading its UCI config and calling the plugin
	# luci.cloudme-test (status to read, set to write the page's own options). No file
	# access (the status file is the agent's: the plugin reads it), no uci write (that would
	# let a LuCI user set dl_base, extra_ca, center, ...).
	jq -e '."luci-app-cloudme-test" | (.read | keys) == ["ubus", "uci"] and .read.uci == ["cloudme-test"] and .read.ubus == {"luci.cloudme-test": ["status"]} and (.write | keys) == ["ubus"] and .write.ubus == {"luci.cloudme-test": ["set"]}' \
	  $(LUCI)/root/usr/share/rpcd/acl.d/luci-app-cloudme-test.json
	for f in scripts/postinst scripts/postrm root/usr/libexec/rpcd/luci.cloudme-test; do \
	  test -x $(LUCI)/$$f && sh -n $(LUCI)/$$f && shellcheck -s sh $(LUCI)/$$f || exit 1; done
	sh -n test/in-luci-owrt.sh && shellcheck -s sh test/in-luci-owrt.sh
	bash -n test/host-luci-owrt.sh && shellcheck test/host-luci-owrt.sh
	./test/check-luci-rpc.sh

# The OpenWrt installer (published as /dl/openwrt/install.sh): static checks, the
# DISTRIB_ARCH -> agent architecture table (the function must stay identical to the
# one of the RAM variant's fetch.sh), refusal of bad options, and what the installer
# does against stubs of uci, opkg/apk, usign, procd's init script and jsonfilter
# (check-openwrt-install.sh). A real router image is tested by the QEMU system test.
# The copy for the tests goes to $(DIST)/dl/openwrt/install.sh; the feeds
# (openwrt/ipk, openwrt/apk) next to it are made by openwrt-feeds and not touched here.
.PHONY: openwrt-installer-check
openwrt-installer-check:
	sh -n openwrt-install.sh
	shellcheck -s sh openwrt-install.sh
	# test/openwrt-arches.txt: DISTRIB_ARCH and the agent architecture, - for unsupported ones.
	while read -r da want; do \
	  got=$$(CMT_TEST_DISTRIB_ARCH=$$da sh openwrt-install.sh --print-arch 2>/dev/null) || got=-; \
	  [ "$$got" = "$$want" ] || { echo "$$da -> $$got, want $$want"; exit 1; }; \
	done < test/openwrt-arches.txt
	! CMT_TEST_DISTRIB_ARCH=arm_xscale sh openwrt-install.sh --print-arch
	! sh openwrt-install.sh --mode fast
	diff <(sed -n '/^agent_arch() {$$/,/^}$$/p' openwrt-install.sh) \
	     <(sed -n '/^agent_arch() {$$/,/^}$$/p' openwrt-tmp/root/usr/libexec/cloudme-test/fetch.sh)
	# The reader for a BusyBox without setsid is the same in the installer, fetch.sh and the
	# LuCI plugin.
	test -n "$$(sed -n '/^read_detached() {$$/,/^}$$/p' openwrt-install.sh)"
	for f in openwrt-tmp/root/usr/libexec/cloudme-test/fetch.sh ../luci/luci-app-cloudme-test/root/usr/libexec/rpcd/luci.cloudme-test; do \
	  diff <(sed -n '/^read_detached() {$$/,/^}$$/p' openwrt-install.sh) <(sed -n '/^read_detached() {$$/,/^}$$/p' $$f) || exit 1; \
	done
	# So is the question whether the router's ujail would wait, in the installer, the plugin and the
	# init script.
	test -n "$$(sed -n '/^ujail_waits() {$$/,/^}$$/p' openwrt-install.sh)"
	for f in openwrt/root/etc/init.d/cloudme-test ../luci/luci-app-cloudme-test/root/usr/libexec/rpcd/luci.cloudme-test; do \
	  diff <(sed -n '/^ujail_waits() {$$/,/^}$$/p' openwrt-install.sh) <(sed -n '/^ujail_waits() {$$/,/^}$$/p' $$f) || exit 1; \
	done
	./test/check-openwrt-install.sh
	mkdir -p $(DIST)/dl/openwrt && install -m 0755 openwrt-install.sh $(DIST)/dl/openwrt/install.sh
	echo "openwrt-installer-check: OK"

# The QEMU system tests: an official OpenWrt image (cached under /cache, checked
# against the release's sha256sums) boots in software emulation (no KVM), and
# the installer, the packages, upgrades, rollbacks, a package upgrade, the RAM
# variant and the removal run in it through the serial console against the
# in-process fake center. They need what openwrt-feeds makes (the feeds of the first
# version in dl/openwrt and those of the upgrade version in build/feeds-up) and the installer copy that
# openwrt-installer-check writes. HARNESS_ARGS adds harness flags (-probe FILE runs
# commands in the guest instead of the scenario). One combination: test-openwrt
# SERIES=24.10 TARGET=x86-64; all of them, one after the other: test-openwrt-all.
SERIES ?= 24.10
TARGET ?= x86-64
OWRT_SERIES ?= 24.10 25.12
OWRT_TARGETS = x86-64 armsr-armv8 armsr-armv7 malta-le malta-be
.PHONY: test-openwrt test-openwrt-all test-openwrt-clock-wait harness openwrt-lock
harness:
	mkdir -p $(DIST)/tools $(DIST)/build
	cd .. && CGO_ENABLED=0 go build -trimpath -o $(DIST)/tools/cmt-owrt-harness ./tools/cmt-owrt-harness

# OpenWrt's servers: the harness boots the image images.lock pins (cached in
# /cache/openwrt-images, checked against the lock's sha256) and serves the guest's official
# feeds from a recording of the same scenario (/cache/openwrt-feeds), recording them through
# OpenWrt's servers only when there is none (with a WARNING). CMT_OWRT_OFFLINE=1 (on the
# command line: run-pkg.sh also puts OpenWrt's servers on 127.0.0.1 then) uses the caches only
# and fails when one lacks something. HARNESS_ARGS=-rerecord records the feeds again.
# openwrt-lock prints the images.lock lines of every combination the targets below run, looked
# up on OpenWrt's servers: the newest release of each series.
OWRT_LOCK_COMBOS = $(foreach s,$(OWRT_SERIES),$(foreach t,$(OWRT_TARGETS),$(s):$(t))) \
  23.05:x86-64 23.05:armsr-armv8 \
  22.03:x86-64 22.03:armvirt-64 22.03:malta-be 22.03:armvirt-32 \
  21.02:x86-64 21.02:armvirt-64 21.02:malta-be 21.02:armvirt-32
openwrt-lock: harness
	@for c in $(OWRT_LOCK_COMBOS); do $(DIST)/tools/cmt-owrt-harness -print-lock -series $${c%%:*} -target $${c#*:} || exit 1; done

test-openwrt: harness openwrt-installer-check
	mkdir -p /cache/openwrt-images
	$(DIST)/tools/cmt-owrt-harness -series $(SERIES) -target $(TARGET) -dist $(DIST) -cache /cache/openwrt-images \
	  -t1 $(T1) -t2 $(T2) -t3 $(T3) -log $(DIST)/build/owrt-$(SERIES)-$(TARGET).log $(HARNESS_ARGS)

# The clock wait the agent has by default (the other runs shorten it to 5 s): installs
# without the override, prints "clock wait: N s" (start of the service to the connection)
# and removes the agent again. It passes when the agent connected within the default
# wait plus a minute.
test-openwrt-clock-wait: harness openwrt-installer-check
	mkdir -p /cache/openwrt-images
	$(DIST)/tools/cmt-owrt-harness -series $(SERIES) -target $(TARGET) -dist $(DIST) -cache /cache/openwrt-images \
	  -t1 $(T1) -t2 $(T2) -t3 $(T3) -log $(DIST)/build/owrt-clock-$(SERIES)-$(TARGET).log -measure-clock-wait

test-openwrt-all: harness openwrt-installer-check
	for s in $(OWRT_SERIES); do for t in $(OWRT_TARGETS); do \
	  $(MAKE) test-openwrt SERIES=$$s TARGET=$$t || exit 1; \
	done; done

# The jail on every OpenWrt release series the installer supports (the newest release of
# each), on x86-64 and on 64-bit ARM, and on 21.02 and 22.03 also on 32-bit MIPS (big-endian)
# and 32-bit ARM: both variants installed with the installer, the
# agent run by procd's ujail (procd-ujail from the release's own feeds) as its user with
# CAP_NET_RAW only, one task answered, then removed. Older procd (21.02, 22.03) only
# starts a program that has a dynamic section: the router builds carry an empty one (see
# tools/elfdyn). Up to JAIL_JOBS guests run at once. One combination:
# test-openwrt-jail SERIES=21.02 TARGET=armvirt-64 (armsr-armv8 from 23.05 on).
JAIL_SERIES ?= 21.02 22.03 23.05 24.10 25.12
JAIL_JOBS ?= 4
.PHONY: test-openwrt-jail test-openwrt-jail-all
test-openwrt-jail: harness openwrt-installer-check
	mkdir -p /cache/openwrt-images
	$(DIST)/tools/cmt-owrt-harness -jail-check -series $(SERIES) -target $(TARGET) -dist $(DIST) -cache /cache/openwrt-images \
	  -t1 $(T1) -log $(DIST)/build/owrt-jail-$(SERIES)-$(TARGET).log $(HARNESS_ARGS)

test-openwrt-jail-all: harness openwrt-installer-check
	./test/openwrt-jail-all.sh $(DIST) $(T1) $(JAIL_JOBS) $(JAIL_SERIES)

# By hand, not in the full check: routers that have been up for weeks. The ujail of OpenWrt 21.02
# does not start its program while the uptime is between 24.86 and 49.71 days. The guest's uptime
# is moved there (-old-uptime), and the agent must not end itself for an upgrade, a reload must
# leave it alone, the installer and the log must say to restart the router, and the agent must start
# and take the upgrade once that time is over; newer releases must go on as ever. ARM targets.
# Needs openwrt-feeds. Run it after a change of ujail_waits (init script, installer, LuCI
# plugin) or of cmd/cloudme-test-agent/ujail.go: make test-openwrt-old-uptime
UPTIME_COMBOS ?= 21.02/armvirt-64 21.02/armvirt-32 22.03/armvirt-64 24.10/armsr-armv8
.PHONY: test-openwrt-old-uptime
test-openwrt-old-uptime: harness openwrt-installer-check
	mkdir -p /cache/openwrt-images $(DIST)/build
	bad=""; for c in $(UPTIME_COMBOS); do \
	  $(DIST)/tools/cmt-owrt-harness -old-uptime -series $${c%/*} -target $${c#*/} -dist $(DIST) -cache /cache/openwrt-images \
	    -t1 $(T1) -t2 $(T2) -log $(DIST)/build/owrt-uptime-$${c%/*}-$${c#*/}.log || bad="$$bad $$c"; \
	done; [ -z "$$bad" ] || { echo "test-openwrt-old-uptime: failed:$$bad"; exit 1; }

# Test programs inside every OpenWrt QEMU target (the kernel's receive stamps, whose
# control message differs by word size and byte order; the stamps of traceroute and MTR,
# TCP_INFO's round trip of a connect, the self-measurement's wake-up tail; SIOCINQ,
# whose number differs by architecture, behind icmpx's Demux.Sync and the TCP probe's
# verdict on a refused connect): the test binaries of PKGS (test/openwrt-exec-all.sh)
# cross-compiled for each target and run as root in the guest with cmt-owrt-harness
# -exec-dir. Needs no dist besides the harness.
EXEC_SERIES ?= 24.10
EXEC_TARGETS ?= x86-64 armsr-armv8 armsr-armv7 malta-le malta-be
EXEC_JOBS ?= 3
EXEC_COUNT ?= 1
EXEC_PKGS ?= rxstamp icmpx pingprobe dnsprobe traceprobe httpprobe runtime/perf
EXEC_RUN ?=
EXEC_AFTER ?=
.PHONY: test-openwrt-exec
test-openwrt-exec: harness
	COUNT=$(EXEC_COUNT) PKGS="$(EXEC_PKGS)" RUN='$(EXEC_RUN)' AFTER='$(EXEC_AFTER)' ./test/openwrt-exec-all.sh $(DIST) $(EXEC_JOBS) $(EXEC_SERIES) $(EXEC_TARGETS)

# The release key chain walk of the RAM variant's fetch.sh against the shared vectors of
# agent/keys (test/in-fetch-chain.sh) in QEMU guests of every series and target the image lock
# pins (test/openwrt-fetch-all.sh): each release's own BusyBox, usign and jsonfilter on every
# byte order and word size. Needs no dist besides the harness. One series:
# test-openwrt-fetch-chain FETCH_SERIES=21.02. A guest without usign fails: this target is a
# gate and takes only the full check.
FETCH_SERIES ?= 21.02 22.03 23.05 24.10 25.12
FETCH_JOBS ?= 4
.PHONY: test-openwrt-fetch-chain
test-openwrt-fetch-chain: harness
	./test/openwrt-fetch-all.sh $(DIST) $(FETCH_JOBS) $(FETCH_SERIES)

# The Merlin installer (published as /dl/merlin/install.sh) and its supervisor script:
# static checks, and the copy of the supervisor inside the installer. The installer
# ends with its one call of main, in braces, so a download that stops early runs
# nothing (a cut inside the braces is a syntax error).
# host-merlin runs both against the fake center in an alpine container.
# The Magisk module of rooted Android phones (v1.5; published inside the module zip): static
# checks. host-android runs the scripts with a stand-in agent in an alpine container.
.PHONY: android-check
android-check:
	for f in android/cloudme-test.sh android/service.sh android/uninstall.sh android/action.sh android/customize.sh \
		android/META-INF/com/google/android/update-binary test/in-android.sh test/host-android.sh; do sh -n $$f || exit 1; done
	shellcheck -s sh android/cloudme-test.sh android/service.sh android/uninstall.sh android/action.sh android/customize.sh \
		android/META-INF/com/google/android/update-binary test/in-android.sh
	shellcheck test/host-android.sh
	test "$$(cat android/META-INF/com/google/android/updater-script)" = '#MAGISK'
	echo "android-check: OK"

# The macOS installer (published as /dl/macos/install.sh): static checks and the copies of the
# LaunchDaemon and the default settings inside it. host-macos runs it against the fake center in a
# container with stand-ins for the commands of macOS (test/fake-macos); test/vm-macos.sh is the test
# on a real macOS, by hand.
.PHONY: macos-check
macos-check:
	for f in macos/install.sh; do sh -n $$f || exit 1; done
	for f in test/fake-macos test/in-macos.sh test/host-macos.sh test/vm-macos.sh; do bash -n $$f || exit 1; done
	shellcheck -s sh macos/install.sh
	shellcheck test/fake-macos test/in-macos.sh test/host-macos.sh test/vm-macos.sh
	test "$$(tail -n 1 macos/install.sh)" = '{ main "$$@"; }'
	test "$$(grep -c 'main "\$$@"' macos/install.sh)" = 1
	./test/check-embedded.sh
	echo "macos-check: OK"

.PHONY: merlin-check
merlin-check:
	for f in merlin/install.sh merlin/cloudme-test.sh test/fake-nvram test/in-merlin.sh; do sh -n $$f || exit 1; done
	shellcheck -s sh merlin/install.sh merlin/cloudme-test.sh test/fake-nvram test/in-merlin.sh
	test "$$(tail -n 1 merlin/install.sh)" = '{ main "$$@"; }'
	test "$$(grep -c 'main "\$$@"' merlin/install.sh)" = 1
	./test/check-embedded.sh
	echo "merlin-check: OK"
