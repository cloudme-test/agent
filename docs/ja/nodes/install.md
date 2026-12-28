---
outline: 2
---
# ノードのインストール

[インストール用トークンを取得](https://www.cloud.me/ja/account/contribute){.cmt-get-token}

[www.cloud.me](https://www.cloud.me/ja/) で新規登録してメールアドレスを確認し、マイアカウントの「ノードを提供」を開きます。
[ノードのルール](./rules)を読んで同意し、**1回限りのインストール用トークン**を取得します。
トークンの有効期間は24時間で、1回だけ使用できます。以下のコマンドの `YOUR_TOKEN` を取得したトークンに置き換えてください。

<!-- open-source: on -->
ノードソフトウェアはオープンソースです：[github.com/cloudme-test/agent](https://github.com/cloudme-test/agent)
<!-- open-source: end -->

## デバイスに合った方法を選ぶ {#choose}

| デバイス | インストール方法 |
|---|---|
| systemdを使うLinux | [コマンド1つ](#linux) |
| aptやdnfで管理したいLinux | [deb / rpmパッケージ](#packages) |
| Dockerを使っている | [docker run](#docker) または [Docker Compose](#compose) |
| Podmanを使っている | [rootあり](#podman) または [rootなし](#podman-rootless) |
| Mac | [コマンド1つ](#macos) | <!-- macos: on -->
| OpenWrt、ImmortalWrtのルーター | [インストールスクリプト](#openwrt) |
| Asuswrt-MerlinのASUSルーター | [インストールスクリプト](#merlin) |
| root化済みのAndroidスマートフォン | [モジュール](#android) |

インストールスクリプトは、ノードが初めて接続すると設定からトークンを削除します。
初回接続前にスクリプトが待機を打ち切った場合は、トークンが残っている場所と削除方法を表示します。
自分で設定に入力したトークン（パッケージ、コンテナ、LuCI設定ページ）は自動で削除されません。以下の各方法に、トークンを削除する手順があります。

### デバイスにほかの人のアカウントがある場合 {#token-file}

インストールスクリプトの実行中は、デバイスのすべてのユーザーがそのコマンドラインを見ることができ、トークンも見えます。
ログインできるのが自分だけなら問題ありません。ほかの人もログインできる場合は、自分だけが読めるファイルにトークンを入れます。
次のコマンドを実行し、トークンを貼り付けてEnterキーを押し、続けてCtrl+Dを押します。

```sh
(umask 077; cat > cloudme-token)
```

以下の各インストールスクリプトのコマンドでは、`--token YOUR_TOKEN` の代わりに `--token-file cloudme-token` と書き、インストール後にファイルを削除します。Linuxの例：

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --token-file cloudme-token
rm cloudme-token
```

## Linux（systemd） {#linux}

root権限とsystemdが必要です。エージェントは専用ユーザー `cloudme-test` として動作し、付与される権限は `CAP_NET_RAW` のみです。
署名付きパッケージで[自動的にアップグレード](./upgrades)します。

### インストール {#linux-install}

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --token YOUR_TOKEN
```

### 確認 {#linux-check}

ノードが接続すると、スクリプトがそのことを表示します。その後は `cloudme-test-agent status` で確認でき、`"connected": true` ならオンラインです。
ログは `sudo journalctl -u cloudme-test` で表示します。

### トークンの削除 {#linux-token}

スクリプトが自動で削除します。ノードが接続する前にスクリプトが待機を打ち切った場合は、ノードがオンラインになってから、
`--token YOUR_TOKEN` を付けずにインストールコマンドをもう一度実行してください。

### アンインストール {#linux-uninstall}

ノードの識別情報を含め、すべてのファイルが削除されます。

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --uninstall
```

### ファイルの保存先 {#linux-files}

スクリプトとパッケージのどちらでインストールした場合も、ファイルの保存先は共通です。

- `/etc/cloudme-test/` に設定が保存されます。所有者はroot、所属グループは `cloudme-test`、パーミッションは0750です。
  `agent.conf` と `extra-ca.pem`（`--extra-ca` を使用した場合）はrootが所有し、エージェントには読み取りのみが許可されます。
- `/var/lib/cloudme-test/` には、エージェント自身が書き込むファイルが保存されます。ノードの識別情報を記録する `identity.json`、通信量カウンター、`bin/` に格納されるアップグレード後のプログラムが含まれます。
  エージェントはそのプログラムをここから実行するため、`/var/lib` のファイルシステムを
  `noexec` 付きでマウントしないでください。このオプションを指定すると、アップグレードは毎回失敗します。
- `/run/cloudme-test/status.json` に現在の状態が記録されます。

## deb / rpmパッケージ {#packages}

上記のスクリプトとパッケージのうち、いずれか一方を使用してください。

### インストール {#packages-install}

Debian / Ubuntuの場合

```sh
sudo install -d -m 0755 /etc/apt/keyrings
curl -fsSL https://www.cloud.me/dl/keys/cloudme-test-packages.gpg | sudo tee /etc/apt/keyrings/cloudme-test.gpg >/dev/null
echo "deb [signed-by=/etc/apt/keyrings/cloudme-test.gpg] https://www.cloud.me/dl/apt stable main" | sudo tee /etc/apt/sources.list.d/cloudme-test.list
sudo apt update && sudo apt install cloudme-test-agent
```

RHEL / AlmaLinux / Rocky / Fedoraの場合

```sh
sudo curl -fsSL -o /etc/yum.repos.d/cloudme-test.repo https://www.cloud.me/dl/rpm/cloudme-test.repo
sudo dnf install cloudme-test-agent
```

次に、トークンを追加してサービスを再起動します。サービスはパッケージのインストール時に起動しており、トークンがない間は待機します。

```sh
echo 'CMT_TOKEN=YOUR_TOKEN' | sudo tee -a /etc/cloudme-test/agent.conf >/dev/null
sudo systemctl restart cloudme-test
```

### 確認 {#packages-check}

`cloudme-test-agent status` に `"connected": true` と表示されればオンラインです。ログは `sudo journalctl -u cloudme-test` で表示します。

### トークンの削除 {#packages-token}

マイアカウントの「自分のノード」にノードが表示されたら、次のコマンドを実行します。

```sh
sudo sed -i '/^CMT_TOKEN=/d' /etc/cloudme-test/agent.conf
```

### アンインストール {#packages-uninstall}

ノードの識別情報を含め、すべてのファイルが削除されます。

Debian / Ubuntuの場合

```sh
sudo apt remove cloudme-test-agent
```

RHEL / AlmaLinux / Rocky / Fedoraの場合

```sh
sudo dnf remove cloudme-test-agent
```

<!-- open-source: on -->
## Docker {#docker}

イメージ：`ghcr.io/cloudme-test/agent`（amd64、arm64、armv7）。ソースコード：[github.com/cloudme-test/agent](https://github.com/cloudme-test/agent)

### インストール {#docker-install}

```sh
docker run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=YOUR_TOKEN -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

`--network host` と `NET_RAW` はPingとトレースルートに必要です。コンテナ内のエージェントは非rootユーザー（uid 377）として動作し、
付与される権限は `NET_RAW` のみです。アップグレードで取得したプログラムは `/data` ボリュームに保存されるため、コンテナの再作成時に新しいイメージは不要です。
上記の `cmt-data` のような名前付きボリュームを使用してください。新規作成したボリュームの所有者は自動的にuid 377になります。
ホストのディレクトリを `/data` にマウントする必要がある場合は、先にそのディレクトリに対して `sudo chown 377:377` を実行してください。パーミッションを0777に設定しないでください。
SELinuxが有効なホストでは、マウントに `:Z` を付けてください（`-v /srv/cloudme-test:/data:Z`）。

### 確認 {#docker-check}

```sh
docker exec cloudme-test-agent /usr/bin/cloudme-test-agent status
```

`"connected": true` と表示されればオンラインです。ログは `docker logs cloudme-test-agent` で表示します。

### トークンの削除 {#docker-token}

トークンはコンテナの設定に残り、`docker inspect` で確認できます。マイアカウントにノードが表示されたら、トークンなしでコンテナを再作成してください。
ノードの識別情報はボリュームに保存されています。

```sh
docker rm -f cloudme-test-agent
docker run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

### アンインストール {#docker-uninstall}

ボリュームにはノードの識別情報が保存されています。

```sh
docker rm -f cloudme-test-agent
docker volume rm cmt-data
```

`--name` を付けずに起動したコンテナにはDockerが名前を付けます。`docker ps` で確認し、`cloudme-test-agent` をその名前に置き換えてください。

## Docker Compose {#compose}

### インストール {#compose-install}

次の内容を `compose.yaml` として保存します。

```yaml
services:
  agent:
    image: ghcr.io/cloudme-test/agent:latest
    restart: always
    network_mode: host
    cap_drop: [ALL]
    cap_add: [NET_RAW]
    security_opt: [no-new-privileges:true]
    environment:
      TOKEN: ${TOKEN:-}
    volumes:
      - cmt-data:/data
volumes:
  cmt-data:
```

このファイルのあるディレクトリで起動します。

```sh
TOKEN=YOUR_TOKEN docker compose up -d
```

Composeはボリュームの名前を `<project>_cmt-data` にします（`<project>` はComposeのプロジェクト名で、既定ではディレクトリ名です）。
`docker run` が使う `cmt-data` とは別のボリュームなので、2つの方法を切り替えると新しいノードの識別情報になります。

### 確認 {#compose-check}

```sh
docker compose exec agent /usr/bin/cloudme-test-agent status
```

`"connected": true` と表示されればオンラインです。ログは `docker compose logs agent` で表示します。

### トークンの削除 {#compose-token}

マイアカウントにノードが表示されたら、`TOKEN=...` を付けずに同じコマンドをもう一度実行してください。Composeがトークンなしでコンテナを再作成し、
ノードの識別情報はボリュームに残ります。

```sh
docker compose up -d
```

### アンインストール {#compose-uninstall}

同じディレクトリで実行します（コンテナとボリュームが削除されます。ボリュームにはノードの識別情報が保存されています）。

```sh
docker compose down -v
```

## Podman（rootあり） {#podman}

Podmanでも同じイメージを使用します。rootで実行すればすべての機能を使えますが、[rootなし](#podman-rootless)ではトレースルートとMTRを実行できません。

### インストール {#podman-install}

Podman 4.4以降では、Quadletファイルを使ってノードをsystemdサービスとして実行できます。まず、トークンをrootだけが読み取れるファイルに保存します。

```sh
sudo install -d -m 0755 /etc/cloudme-test
sudo install -m 0600 /dev/null /etc/cloudme-test/agent.env
echo 'TOKEN=YOUR_TOKEN' | sudo tee /etc/cloudme-test/agent.env >/dev/null
```

次の内容を `/etc/containers/systemd/cloudme-test-agent.container` として保存します。

```ini
[Unit]
Description=Cloud.me Test node

[Container]
Image=ghcr.io/cloudme-test/agent:latest
ContainerName=cloudme-test-agent
Network=host
DropCapability=all
AddCapability=NET_RAW
NoNewPrivileges=true
Volume=cmt-data:/data
EnvironmentFile=/etc/cloudme-test/agent.env

[Service]
Restart=always

[Install]
WantedBy=multi-user.target default.target
```

続いて起動します。

```sh
sudo systemctl daemon-reload
sudo systemctl start cloudme-test-agent
```

`[Install]` セクションにより、ノードは起動のたびに自動で開始されます（Quadletが生成したサービスでは `systemctl enable` は使えません）。
アップグレード後はエージェントがいったん終了し、systemdが新しいバージョンで再起動します。新しいバージョンは `cmt-data` ボリュームに保存されます。

### 確認 {#podman-check}

```sh
sudo podman exec cloudme-test-agent /usr/bin/cloudme-test-agent status
```

`"connected": true` と表示されればオンラインです。ログは `sudo journalctl -u cloudme-test-agent` で表示します。

### トークンの削除 {#podman-token}

マイアカウントにノードが表示されたら、トークンを削除して再起動してください（ノードの識別情報はボリュームに保存されています）。

```sh
sudo sed -i '/^TOKEN=/d' /etc/cloudme-test/agent.env
sudo systemctl restart cloudme-test-agent
```

### アンインストール {#podman-uninstall}

ボリュームにはノードの識別情報が保存されています。

```sh
sudo systemctl stop cloudme-test-agent
sudo rm /etc/containers/systemd/cloudme-test-agent.container /etc/cloudme-test/agent.env
sudo systemctl daemon-reload
sudo podman volume rm cmt-data
```

### systemdを使わない場合 {#podman-single}

systemdを使わない場合も、Dockerと同じオプションを指定した1つのコマンドで実行できます。アップグレード後にコンテナは再起動しますが、
マシンを再起動した後は自動では起動しません。

```sh
sudo podman run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=YOUR_TOKEN -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

アンインストールするには、次のコマンドを実行します。

```sh
sudo podman rm -f cloudme-test-agent
sudo podman volume rm cmt-data
```

## Podman（rootなし、機能制限あり） {#podman-rootless}

root権限のないユーザーでもノードを実行できますが、使える機能は少なくなります。**トレースルートとMTRは実行できません**（rootなしのPodmanではrawソケットを使えないためです）。
また、Pingが使えるのは、カーネルがコンテナのグループによるpingソケットの使用を許可している場合に限られます。次のコマンドで確認します。

```sh
sysctl net.ipv4.ping_group_range
```

2つの数値には、コンテナがホスト上で使用するグループが含まれている必要があります。`0 2147483647` はすべてのグループを含みます。
`1 0`（グループなし）と表示された場合は、次のように許可します。

```sh
echo 'net.ipv4.ping_group_range = 0 2147483647' | sudo tee /etc/sysctl.d/90-cloudme-test-ping.conf
sudo sysctl --system
```

### インストール {#podman-rootless-install}

そのユーザーとして、同じQuadletユニットと並べてトークンを `~/.config/containers/systemd/` に保存します。違うのはトークンのファイルだけです。

```sh
mkdir -p ~/.config/containers/systemd
cd ~/.config/containers/systemd
install -m 0600 /dev/null cloudme-test-agent.env
echo 'TOKEN=YOUR_TOKEN' > cloudme-test-agent.env
```

次の内容を `~/.config/containers/systemd/cloudme-test-agent.container` として保存します。

```ini
[Unit]
Description=Cloud.me Test node

[Container]
Image=ghcr.io/cloudme-test/agent:latest
ContainerName=cloudme-test-agent
Network=host
DropCapability=all
AddCapability=NET_RAW
NoNewPrivileges=true
Volume=cmt-data:/data
EnvironmentFile=cloudme-test-agent.env

[Service]
Restart=always

[Install]
WantedBy=default.target
```

ディレクトリを付けない `EnvironmentFile` は、ユニットファイルと同じ場所にあるファイルを指します。起動し、ログアウト後や再起動後も動き続けるようにします。

```sh
systemctl --user daemon-reload
systemctl --user start cloudme-test-agent
sudo loginctl enable-linger "$USER"
```

`sudo loginctl enable-linger` と、上記の確認で必要と分かった場合の `net.ipv4.ping_group_range` の設定は、管理者権限が必要な一度きりの手順です。
`systemctl --user` は、そのユーザー自身のログインセッションで実行してください。`su` や `sudo -u` の後では、そのユーザーのsystemdに接続できません。

名前付きボリュームの代わりにホストのディレクトリを使う場合、そのディレクトリは、そのユーザーの名前空間内でuid 377の所有になっている必要があります。
そのユーザーとして `podman unshare chown 377:377 <directory>` を実行してください（通常の `chown 377:377` では別のユーザーの所有になります）。
SELinuxが有効なホストでは `:Z` を付けてください（`Volume=/srv/cloudme-test:/data:Z`）。

### 確認 {#podman-rootless-check}

```sh
podman exec cloudme-test-agent /usr/bin/cloudme-test-agent status
```

`"connected": true` と表示されればオンラインです。ログは `journalctl --user -u cloudme-test-agent` で表示します。

マイアカウントの「自分のノード」には、このノードがトレースルートとMTRを実行できないことが表示されます。[rootで実行](#podman)すると、この2つも使えるようになります。

### トークンの削除 {#podman-rootless-token}

マイアカウントにノードが表示されたら、トークンを削除して再起動してください。

```sh
sed -i '/^TOKEN=/d' ~/.config/containers/systemd/cloudme-test-agent.env
systemctl --user restart cloudme-test-agent
```

### アンインストール {#podman-rootless-uninstall}

そのユーザーとして実行します。ボリュームにはノードの識別情報が保存されています。

```sh
systemctl --user stop cloudme-test-agent
rm ~/.config/containers/systemd/cloudme-test-agent.container ~/.config/containers/systemd/cloudme-test-agent.env
systemctl --user daemon-reload
podman volume rm cmt-data
```

<!-- open-source: end -->

<!-- macos: on -->
## macOS {#macos}

Mac miniなど、常時起動しているMac向けです。macOS 13以降が必要で、AppleシリコンとIntelプロセッサに対応しています。インストーラーが行うこと、スリープ、VPN、プライバシーについては、
[macOSノード](./macos)を参照してください。

### インストール {#macos-install}

「ターミナル」を開いてコマンドを貼り付け、パスワードを求められたら、このMacの管理者パスワードを入力します（入力した文字は表示されません）。

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --token YOUR_TOKEN
```

管理者権限が必要なのはインストーラーだけです。ノードは管理者権限のない専用アカウントで動作し、署名付きパッケージで[自動的にアップグレード](./upgrades)します。

### VPNを迂回してインストール {#macos-real-line}

このコマンドでインストールすると、VPNアプリの接続中も、ノードはMac本来の回線とパブリックIPアドレスを使います。勤務先や学校のVPNでは使わないでください。
迂回できるVPNについては、[VPNとプロキシのアプリ](./macos#real-line)を参照してください。

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --token YOUR_TOKEN --real-line
```

すでにノードを運用しているMacでは、`--token YOUR_TOKEN` を省いて実行してください。この設定は、インストーラーを再度実行しても変わりません。
設定をオフにするには、次のコマンドを実行します。トークンは不要で、ノードとその他の設定は残ります。

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --no-real-line
```

### 確認 {#macos-check}

ノードが接続すると、スクリプトがそのことを表示します。その後は次のコマンドで確認できます。

```sh
/Library/cloudme-test/bin/cloudme-test-agent status
```

`"connected": true` と表示されればオンラインです。ログは `/private/var/log/cloudme-test/agent.log` にあります。

### トークンの削除 {#macos-token}

スクリプトが自動で削除します。ノードが接続する前にスクリプトが待機を打ち切った場合は、ノードがオンラインになってから、
`--token YOUR_TOKEN` を付けずにインストールコマンドをもう一度実行してください。

### アンインストール {#macos-uninstall}

ノードの識別情報を含むすべてのファイルと、サービス、専用アカウントが削除されます。Mac本体の「ターミナル」で実行してください。
アカウントを削除するため、「ターミナル」にコンピュータの管理を許可するかどうかをmacOSが尋ねます。「許可」をクリックしてください。

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --uninstall
```
<!-- macos: end -->

## OpenWrt {#openwrt}

### インストール {#openwrt-install}

OpenWrt 21.02のみ：ルーターの連続稼働が24日を超えている場合は、ノードをインストールする前、ノードのパッケージを自分で（opkgやLuCIで）更新する前、またはノードの設定を変更する前に、ルーターを再起動してください。そのままでは、このバージョンのOpenWrtはノードを起動できません。OpenWrt 22.03以降は影響を受けません。

ノードのパッケージがv2.4.1以降であれば、このようなルーターでLuCIや `reload` を使って新しい設定を適用しても、稼働中のノードは停止しません。新しい設定は、ルーターの再起動後に有効になります。ノードの自動アップグレードではパッケージは更新されません。[更新の方法](./upgrades#openwrt-package)をご覧ください。

SSHでルーターに接続し、rootで実行します。

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --token YOUR_TOKEN
```

スクリプトは空き容量に応じて、フラッシュメモリに保存するビルドと、起動のたびにメモリにダウンロードするビルドのいずれかを選びます。
`--mode flash` または `--mode tmp` でビルドを明示的に指定できます。`--luci` を指定するとLuCI設定ページもインストールされます。
エージェントはujail内で専用ユーザー `cloudme-test` として動作し、付与される権限は `CAP_NET_RAW` のみです。
メモリを使用するビルドでは、起動時にプログラムをダウンロードするたびに、そのリリース署名を検証します。

### 確認 {#openwrt-check}

```sh
cat /tmp/cloudme-test/status.json
```

`"connected": true` と表示されればオンラインです。ログは `logread -e cloudme-test` で表示します。`--luci` を指定した場合は、LuCIの「サービス > Cloud.me Test」でも確認できます。

### トークンの削除 {#openwrt-token}

スクリプトが自動で削除します。ノードが接続する前にスクリプトが待機を打ち切った場合や、LuCI設定ページでトークンを入力した場合（入力欄を空にするまで残ります）は、次のコマンドを実行します。

```sh
uci delete cloudme-test.main.token
uci commit cloudme-test
/etc/init.d/cloudme-test reload
```

### アンインストール {#openwrt-uninstall}

パッケージ、フィードとその鍵、すべてのファイルが削除されます。

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --uninstall
```

## Asuswrt-Merlin {#merlin}

### インストール {#merlin-install}

ルーターの管理者アカウントでSSH接続して実行します。ルーターはARMv7またはARM64で、JFFSが有効になっている必要があります
（Administration > System > Persistent JFFS2 partition）。

```sh
curl -fsSL https://www.cloud.me/dl/merlin/install.sh | sh -s -- --token YOUR_TOKEN
```

Asuswrt-Merlinのファームウェアにはアドオン向けの専用ユーザーや権限分離の仕組みがないため、エージェントはrootとして動作します。
`/jffs` の所有者とパーミッションは、ファームウェアの既定値（root、0755）のままにし、制限を緩めないでください。

### 確認 {#merlin-check}

```sh
/jffs/addons/cloudme-test/cloudme-test.sh status
```

`"connected": true` と表示されればオンラインです。ログは `/tmp/cloudme-test/agent.log` にあります。

### トークンの削除 {#merlin-token}

スクリプトが自動で削除します。ノードが接続する前にスクリプトが待機を打ち切った場合は、ノードがオンラインになってから、
`--token YOUR_TOKEN` を付けずにインストールコマンドをもう一度実行してください。

### アンインストール {#merlin-uninstall}

すべてのファイルと、起動時にノードを開始する `/jffs/scripts/services-start` の行が削除されます。

```sh
curl -fsSL https://www.cloud.me/dl/merlin/install.sh | sh -s -- --uninstall
```

## Androidスマートフォン（root化済み） {#android}

モバイルデータ通信の測定に使えます。Magisk、KernelSU、APatchのいずれかでroot化した、Android 8.0以降のスマートフォンが必要です。

設定、バッテリー、通信量、DNS、既知の問題については、[Androidノード](./android)を参照してください。

### インストール {#android-install}

1. モジュール [cloudme-test-android.zip](https://www.cloud.me/dl/android/cloudme-test-android.zip) をダウンロードします。
   Magisk（またはKernelSU、APatch）の「モジュール」でストレージからインストールし、スマートフォンを再起動します。
   モジュールにはarm64とarmv7用のプログラムが含まれています。インストーラーはスマートフォンのCPUに対応するものだけを残し、
   パッケージ内のチェックサムで検証します。
   Magiskはモジュールの署名を検証しないため、ダウンロード後にZIPファイルのSHA-256値（`sha256sum cloudme-test-android.zip`）を [SHA256SUMS](https://www.cloud.me/dl/android/SHA256SUMS) と照合します。
2. スマートフォンは、次のいずれかの方法で紐付けます。
   - **トークンファイル**を使う場合は、マイアカウントでインストール用トークンを取得し、「トークンファイルをダウンロード」をタップします。
     ブラウザーが `cloudme-test-token.txt` をスマートフォンの「ダウンロード」フォルダーに保存します。
     モジュールはスマートフォンの起動時にファイルを読み取り、その後も定期的に読み取ります。Magiskでモジュールの
     「アクション」ボタンをタップしたときにも読み取ります。
     ファイルにはインストール用トークンを1つだけ入れてください。読み取ったファイルは、内容にかかわらずすぐに削除されます。
     「すべてのファイルへのアクセス」権限があるアプリは、「ダウンロード」フォルダー内のファイルを読み取れます。
     トークンは24時間有効で、1回だけ使用できます。気になる場合は、下のコマンドを使ってください。
   - **rootシェル**（Termuxで `su`、またはパソコンから `adb shell su`）で次のコマンドを実行します。

     ```sh
     su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh bind YOUR_TOKEN'
     ```

### 確認 {#android-check}

Magiskでモジュールの「アクション」ボタンをタップするか、次のコマンドを実行します。

```sh
su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh status'
```

### トークンの削除 {#android-token}

モジュールが自動で削除します。ノードが接続するか、中央サーバーがトークンを拒否すると、設定からトークンが削除されます。

### アンインストール {#android-uninstall}

Magiskでモジュールを削除し、スマートフォンを再起動してください。ノードの識別情報を含め、`/data/adb/cloudme-test` 全体が削除されます。

## インストール後 {#after-installing}

- マイアカウントの「自分のノード」にノードが表示されます。新しいノードは**1時間の試験運用**を行い、自動で審査されます。
  審査に通過したノードは、観察期間中に実際のタスクを処理します。この期間に獲得したクレジットは、
  観察期間が終了すると付与されます（[ノードのルール](./rules)を参照してください）。
- 日次・月次の通信量上限と稼働時間帯を設定できます。一時停止やアンインストールはいつでも可能です（アンインストールするとすべてのファイルが削除されます）。
- ノードはアウトバウンド接続のみを行い、どのポートでも待ち受けません。
- ノードの提供をやめるには、まずデバイスからアンインストールし、次にマイアカウントの「自分のノード」でそのノードを削除します。
  削除したノードは一覧から消え、タスクは割り当てられず、再接続もできません。保留中のクレジットは通常どおり検証されます。同じデバイスで再びノードを動かすには、新しいトークンが必要です。

## 自動アップグレード {#automatic-upgrades}

ノードは新バージョンの署名を検証し、自動でインストールします。「自分のノード」にアップグレードの失敗が表示された場合や、自分のディレクトリをマウントする場合は、
[アップグレードとディレクトリの権限](./upgrades)を参照してください。
