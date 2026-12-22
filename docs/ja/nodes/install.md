# ノードのインストール

[www.cloud.me](https://www.cloud.me/) で新規登録してメールアドレスを認証し、マイアカウントの「ノードを提供」を開きます。
[ノードのルール](./rules)を読んで同意し、**ワンタイムインストールトークン**を取得します。
トークンの有効期間は24時間で、1回だけ使用できます。インストールスクリプト（Linux、OpenWrt、Merlin）は、ノードが初めて接続すると設定からトークンを削除します。
初回接続前にスクリプトが待機を打ち切った場合は、トークンが残っている場所と削除方法を表示します。
設定に手動で入力したトークン（deb / rpm パッケージ、LuCI 設定ページ）は自動で削除されません。
保存先と削除方法は、以下の各セクションに記載しています。

## Linux（systemd） {#linux-systemd}

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --token YOUR_TOKEN
```

root 権限と systemd が必要です。エージェントは専用ユーザー `cloudme-test` として動作し、付与される権限は `CAP_NET_RAW` のみです。
署名付きパッケージを使って自動でアップグレードします。アンインストールするには、以下のコマンドを実行します。

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --uninstall
```

スクリプトとパッケージのどちらでインストールした場合も、ファイルの保存先は共通です。

- `/etc/cloudme-test/` に設定が保存されます。所有者は root、所属グループは `cloudme-test`、パーミッションは0750です。
  `agent.conf` と `extra-ca.pem`（`--extra-ca` を使用した場合）は root が所有し、エージェントには読み取りのみが許可されます。
- `/var/lib/cloudme-test/` には、エージェント自身が書き込むファイルが保存されます。ノードの識別情報を記録する `identity.json`、通信量カウンター、`bin/` に格納されるアップグレード後のプログラムが含まれます。
  エージェントはそのプログラムをここから実行するため、`/var/lib` のファイルシステムを
  `noexec` 付きでマウントしないでください。このオプションを指定すると、アップグレードは毎回失敗します。
- `/run/cloudme-test/status.json` に現在の状態が記録されます。

### パッケージリポジトリ（deb / rpm） {#package-repositories-deb-rpm}

パッケージからもインストールできます。上記の1行のスクリプトとパッケージのうち、いずれか一方を使用してください。

Debian / Ubuntu の場合

```sh
sudo install -d -m 0755 /etc/apt/keyrings
curl -fsSL https://www.cloud.me/dl/keys/cloudme-test-packages.gpg | sudo tee /etc/apt/keyrings/cloudme-test.gpg >/dev/null
echo "deb [signed-by=/etc/apt/keyrings/cloudme-test.gpg] https://www.cloud.me/dl/apt stable main" | sudo tee /etc/apt/sources.list.d/cloudme-test.list
sudo apt update && sudo apt install cloudme-test-agent
```

RHEL / AlmaLinux / Rocky / Fedora の場合

```sh
sudo curl -fsSL -o /etc/yum.repos.d/cloudme-test.repo https://www.cloud.me/dl/rpm/cloudme-test.repo
sudo dnf install cloudme-test-agent
```

次に、`/etc/cloudme-test/agent.conf` に `CMT_TOKEN=YOUR_TOKEN` の行を追加し、
`sudo systemctl restart cloudme-test` を実行します。パッケージのインストール時にサービスが有効化されて起動します。トークンが未設定の場合、サービスは待機します。
この行は自動で削除されません。マイアカウントの「マイノード」にノードが表示されたら、
`sudo sed -i '/^CMT_TOKEN=/d' /etc/cloudme-test/agent.conf` を実行して削除してください。

パッケージからインストールした場合も、エージェントは署名を検証したうえで自動アップグレードします。新バージョンを `/var/lib/cloudme-test/bin` にダウンロードし、そのディレクトリから実行します。
この処理に apt / dnf は使用しません。この場合も、`/var/lib` を `noexec` 付きでマウントしないでください。
apt / dnf でパッケージをアップグレードすると `/usr/bin/cloudme-test-agent` が置き換わります。エージェントは2つのバージョンのうち新しい方を起動します。

<!-- open-source: on -->
## Docker {#docker}

```sh
docker run -d --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=YOUR_TOKEN -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

`--network host` と `NET_RAW` は Ping とトレースルートに必要です。コンテナ内のエージェントは非 root ユーザー（uid 377）として動作し、
付与される権限は `NET_RAW` のみです。アップグレードで取得したプログラムは `/data` ボリュームに保存されるため、コンテナの再作成時に新しいイメージは不要です。
上記の `cmt-data` のような名前付きボリュームを使用してください。新規作成したボリュームの所有者は自動的に uid 377 になります。
ホストのディレクトリを `/data` にマウントする必要がある場合は、先にそのディレクトリに対して `sudo chown 377:377` を実行してください。パーミッションを0777に設定しないでください。
SELinux が有効なホストでは、マウントに `:Z` を付けてください（`-v /srv/cloudme-test:/data:Z`）。

トークンはコンテナの設定に残り、`docker inspect` で確認できます。マイアカウントにノードが表示されたら、
`-e TOKEN` を指定せずにコンテナを再作成してください。ノードの識別情報はボリュームに保存されています。まず `docker rm -f <container>` を実行し、
次に上記のコマンドから `-e TOKEN=...` を除いて実行します。

### Docker Compose {#docker-compose}

同じ設定を `compose.yaml` に書くと次のようになります。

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

このファイルのあるディレクトリで `TOKEN=YOUR_TOKEN docker compose up -d` を実行して起動します。マイアカウントにノードが表示されたら、
`TOKEN=...` を付けずにもう一度 `docker compose up -d` を実行してください。Compose がトークンなしでコンテナを再作成し、
ノードの識別情報はボリュームに残ります。

Compose はボリュームの名前を `<project>_cmt-data` にします（`<project>` は Compose のプロジェクト名で、既定ではディレクトリ名です）。
`docker run` が使う `cmt-data` とは別のボリュームなので、2つの方法を切り替えると新しいノードの識別情報になります。
アンインストールするには、同じディレクトリで `docker compose down -v` を実行します
（コンテナとボリュームが削除されます。ボリュームにはノードの識別情報が保存されています）。

## Podman {#podman}

Podman でも同じイメージを使用します。root で実行すればすべての機能を使えますが、root なしではトレースルートと MTR を実行できません。

### root で実行（推奨） {#podman-rootful}

Podman 4.4 以降では、Quadlet ファイルを使ってノードを systemd サービスとして実行できます。まず、トークンを root だけが読み取れるファイルに保存します。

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

`[Install]` セクションにより、ノードは起動のたびに自動で開始されます（Quadlet が生成したサービスでは `systemctl enable` は使えません）。
アップグレード後はエージェントがいったん終了し、systemd が新しいバージョンで再起動します。新しいバージョンは `cmt-data` ボリュームに保存されます。
マイアカウントにノードが表示されたら、トークンを削除して再起動してください（ノードの識別情報はボリュームに保存されています）。

```sh
sudo sed -i '/^TOKEN=/d' /etc/cloudme-test/agent.env
sudo systemctl restart cloudme-test-agent
```

systemd を使わない場合も、Docker と同じオプションを指定した 1 つのコマンドで実行できます。アップグレード後にコンテナは再起動しますが、
マシンを再起動した後は自動では起動しません。

```sh
sudo podman run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=YOUR_TOKEN -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

アンインストールするには、`sudo systemctl stop cloudme-test-agent` を実行し、2つのファイル（`/etc/containers/systemd/cloudme-test-agent.container`
と `/etc/cloudme-test/agent.env`）を削除して、`sudo systemctl daemon-reload` を実行します。最後に `sudo podman volume rm cmt-data` を実行してください
（このボリュームにはノードの識別情報が保存されています）。

### root なしで実行（機能制限あり） {#podman-rootless}

root 権限のないユーザーでもノードを実行できますが、使える機能は少なくなります。**トレースルートと MTR は実行できません**（root なしの Podman では raw ソケットを使えないためです）。
また、Ping が使えるのは、カーネルがコンテナのグループによる ping ソケットの使用を許可している場合に限られます。次のコマンドで確認します。

```sh
sysctl net.ipv4.ping_group_range
```

2つの数値には、コンテナがホスト上で使用するグループが含まれている必要があります。`0 2147483647` はすべてのグループを含みます。
`1 0`（グループなし）と表示された場合は、次のように許可します。

```sh
echo 'net.ipv4.ping_group_range = 0 2147483647' | sudo tee /etc/sysctl.d/90-cloudme-test-ping.conf
sudo sysctl --system
```

そのユーザーとして、同じ Quadlet ユニットと並べてトークンを `~/.config/containers/systemd/` に保存します。違うのはトークンのファイルだけです。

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
`systemctl --user` は、そのユーザー自身のログインセッションで実行してください。`su` や `sudo -u` の後では、そのユーザーの systemd に接続できません。

マイアカウントにノードが表示されたら、トークンを削除し（`sed -i '/^TOKEN=/d' ~/.config/containers/systemd/cloudme-test-agent.env`）、
`systemctl --user restart cloudme-test-agent` を実行してください。マイアカウントの「マイノード」には、このノードがトレースルートと MTR を実行できないことが表示されます。
上記のように root で実行すると、この2つも使えるようになります。

名前付きボリュームの代わりにホストのディレクトリを使う場合、そのディレクトリは、そのユーザーの名前空間内で uid 377 の所有になっている必要があります。
そのユーザーとして `podman unshare chown 377:377 <directory>` を実行してください（通常の `chown 377:377` では別のユーザーの所有になります）。
SELinux が有効なホストでは `:Z` を付けてください（`Volume=/srv/cloudme-test:/data:Z`）。

アンインストールするには、そのユーザーとして `systemctl --user stop cloudme-test-agent` を実行し、2つのファイル
（`~/.config/containers/systemd/cloudme-test-agent.container` と `~/.config/containers/systemd/cloudme-test-agent.env`）を削除して、
`systemctl --user daemon-reload` を実行します。最後に `podman volume rm cmt-data` を実行してください
（このボリュームにはノードの識別情報が保存されています）。

<!-- open-source: end -->

## OpenWrt {#openwrt}

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --token YOUR_TOKEN
```

スクリプトは空き容量に応じて、フラッシュメモリに保存するビルドと、起動のたびにメモリにダウンロードするビルドのいずれかを選びます。
`--mode flash` または `--mode tmp` でビルドを明示的に指定できます。`--luci` を指定すると LuCI 設定ページもインストールされます。
エージェントは ujail 内で専用ユーザー `cloudme-test` として動作し、付与される権限は `CAP_NET_RAW` のみです。
メモリを使用するビルドでは、起動時にプログラムをダウンロードするたびに、そのリリース署名を検証します。

トークンは `/etc/config/cloudme-test` に保存されます（パーミッションは0600で、root のみ読み取れます）。
LuCI 設定ページで入力したトークンは、入力欄を空にするか、`uci delete cloudme-test.main.token; uci commit cloudme-test` を実行するまで残ります。

## Asuswrt-Merlin {#asuswrt-merlin}

```sh
curl -fsSL https://www.cloud.me/dl/merlin/install.sh | sh -s -- --token YOUR_TOKEN
```

Asuswrt-Merlin のファームウェアにはアドオン向けの専用ユーザーや権限分離の仕組みがないため、エージェントは root として動作します。
`/jffs` の所有者とパーミッションは、ファームウェアの既定値（root、0755）のままにし、制限を緩めないでください。

## Android スマートフォン（root 化済み）

モバイルデータ通信の測定に使えます。Magisk、KernelSU、APatch のいずれかで root 化した、Android 8.0 以降のスマートフォンが必要です。

Android ノードは、v2.0.0 から安定版チャンネルで提供されています。それより前はベータチャンネルで提供され、モジュールが `agent.conf` に `CMT_CHANNEL=beta` を書き込み、そのすぐ上の行に `# CMT_CHANNEL_SET_BY=installer` を追加していました。v2.0.0 以降のモジュールは、この2行を削除します。以前のモジュールをインストールしている場合は、モジュールをもう一度ダウンロードし、上書きでインストールしてください。スマートフォンは同じノードのまま引き継がれます。`agent.conf` でチャンネルを手動で設定した場合は、その設定が保持されます。

1. モジュール [cloudme-test-android.zip](https://www.cloud.me/dl/android/cloudme-test-android.zip) をダウンロードします。
   Magisk（または KernelSU、APatch）の「モジュール」でストレージからインストールし、スマートフォンを再起動します。
   モジュールには arm64 と armv7 用のプログラムが含まれています。インストーラーはスマートフォンの CPU に対応するものだけを残し、
   パッケージ内のチェックサムで検証します。
   Magisk はモジュールの署名を検証しないため、ダウンロード後に ZIP ファイルの SHA-256 値（`sha256sum cloudme-test-android.zip`）を [SHA256SUMS](https://www.cloud.me/dl/android/SHA256SUMS) と照合します。
2. スマートフォンは、次のいずれかの方法で紐付けます。
   - **トークンファイル**を使う場合は、マイアカウントでインストールトークンを取得し、「トークンファイルをダウンロード」をタップします。
     ブラウザーが `cloudme-test-token.txt` をスマートフォンの「ダウンロード」フォルダーに保存します。
     モジュールはスマートフォンの起動時にファイルを読み取り、その後も定期的に読み取ります。Magisk でモジュールの
     「アクション」ボタンをタップしたときにも読み取ります。
     ファイルにはインストールトークンを1つだけ入れてください。読み取ったファイルは、内容にかかわらずすぐに削除されます。
     「すべてのファイルへのアクセス」権限があるアプリは、「ダウンロード」フォルダー内のファイルを読み取れます。
     トークンは24時間有効で、1回だけ使用できます。気になる場合は、下のコマンドを使ってください。
   - **root シェル**（Termux で `su`、またはパソコンから `adb shell su`）で次のコマンドを実行します。

     ```sh
     su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh bind YOUR_TOKEN'
     ```

   ノードが接続するか、中央サーバーがトークンを拒否すると、設定からトークンが削除されます。

ノードは root として動作し、すべてのファイルを `/data/adb/cloudme-test` に保存します（アクセスは root のみ）。
モジュールを更新してもノードの識別情報は保持されます。

- `module.conf` はモジュールの設定です。`ONLY_CELLULAR=1`（既定）では、ノードはモバイルデータ通信時のみ動作します。
  Wi-Fi に接続すると停止し、モバイルデータ通信に戻ると再開します。自宅ですでに別のノード（ルーター、コンピューター、
  別のスマートフォン）が稼働している場合は、`ONLY_CELLULAR=1` のままにしてください。`ONLY_CELLULAR=0` にすると、
  スマートフォンは自宅の Wi-Fi でそのノードと同じ IPv4 アドレスを使うことになり、1 つの IPv4 アドレスを共有する 2 つのノードは、
  手動審査に回されます。`WAKELOCK=charging`（既定）は充電中のスリープを防ぎます。
  `always` は常にスリープを防ぎます（バッテリーの消費が増えます）。`off` はスリープを防がず、画面が消えるとノードはオフラインになります。
  設定を変更したら、`su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh restart'` を実行してください。
- `agent.conf` と `identity.json` はノードの設定と識別情報です。`run/` には稼働状態とログ（`agent.log`、
  `supervisor.log`）、`bin/` には自動アップグレードでダウンロードしたプログラムが保存されます。

充電していないときに画面が消えると、スマートフォンは通常どおりスリープします。v2.0.0 以降のノードは、接続を維持するために
約25秒ごとにスマートフォンを一瞬だけ起こし、テストの実行時にも起こすため、オンラインの状態が続きます。
それより前のバージョンは、その間のほとんどの時間がオフラインでした。この動作により、バッテリーを少し消費します。
`WAKELOCK=off` では、ノードはスマートフォンを起こさず、スリープのたびにオフラインになります。
`WAKELOCK=always` では、スマートフォンがまったくスリープしないため、バッテリーの消費が目に見えて増えます。

稼働状態を確認するには、Magisk でモジュールの「アクション」ボタンをタップするか、
`su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh status'` を実行してください。
状態表示の `network:` 行の末尾にある `private_dns=` は、設定値と区別して、
端末がそのネットワークで現在プライベート DNS を実際に使用しているかどうか
（`off`、`opportunistic`、`hostname`）を示します。設定が「自動」の場合、
ネットワークの DNS サーバーが DNS over TLS に対応していない間は `off` と表示されます。

モジュールをアップグレードしても、`/data/adb/cloudme-test/module.conf` は
加えた変更も含めてそのまま保持されます。このファイルがそこにコピーされるのは、
モジュールを初めてインストールするときだけです。新しいバージョンの設定と注記は、
モジュール内のコピー `/data/adb/modules/cloudme-test/module.conf` にあります。

Android ノードの月間通信量上限は既定で **2 GB** です。マイアカウントの「マイノード」で 30 GB まで変更できます。
日次上限は既定では設定されていません。

ノードは、現在のネットワーク（通信事業者）の DNS サーバーで名前を解決します。スマートフォンの「プライベート DNS」は使用しません。
これはどの設定モードでも同じです。「プライベート DNS プロバイダのホスト名」に設定している場合も、ノード自身の名前解決と
「ノードのリゾルバー」を使用する DNS テストでは、ネットワークの DNS サーバーを使用し、プライベート DNS サーバーには問い合わせません。
ネットワークの DNS サーバーのうち、そのネットワークから到達する経路があるものだけを使用します（IPv4 のみのモバイルネットワークで、
通信事業者が IPv6 の DNS サーバーを先に指定していても、名前を解決できます）。サーバーに到達できない場合は次のサーバーに問い合わせ、
ノード自身の名前解決では応答がない場合も次のサーバーに問い合わせます。
ネットワークから DNS サーバーを取得できない場合、または取得した DNS サーバーがどれも応答しない場合、
ノードは中央サーバーへの接続に限りパブリック DNS リゾルバー（223.5.5.5, 1.1.1.1）を使用します。
測定では、この代替リゾルバーは使用しません。

アンインストールするには、Magisk でモジュールを削除して再起動してください。ノードの識別情報を含め、`/data/adb/cloudme-test` 全体が削除されます。
その後、マイアカウントで対象のノードを削除してください。

### 既知の問題（Android） {#known-issues-android}

- 通信事業者の DNS サーバーがいずれも利用できない場合、ノード自身の名前解決には 2 分間、パブリック DNS リゾルバーを使用します。
  パブリック DNS リゾルバーへのアクセスが遮断されるネットワークでは、再接続に最大 2 分余分にかかることがあり、スマートフォンのスリープ中はさらに長引くことがあります。

## インストール後 {#after-installing}

- マイアカウントの「マイノード」にノードが表示されます。新しいノードは**1時間の試験運用**を行い、自動で審査されます。
  審査に通過したノードは、72時間の監視期間中に実際のタスクを処理します。この期間に獲得したクレジットは、
  監視期間が終了すると付与されます（[ノードのルール](./rules)を参照してください）。
- 日次・月次の通信量上限と稼働時間帯を設定できます。一時停止やアンインストールはいつでも可能です（アンインストールするとすべてのファイルが削除されます）。
- ノードはアウトバウンド接続のみを行い、どのポートでも待ち受けません。

## 自動アップグレード {#automatic-upgrades}

ノードは新バージョンを自動でダウンロードし、署名を検証してからインストールします。
ルートディレクトリからアップグレード先までのすべてのディレクトリについて、所有者が root またはノードの実行ユーザーであり、
所属グループにもその他のユーザーにも書き込み権限がない場合に限り、ノードはアップグレード後のプログラムを起動します。
アップグレード先より上位に限り、`/tmp` のように root が所有し、スティッキービットが設定されたディレクトリも認められます。
条件を満たさない場合、新バージョンのインストールも起動も行わず、現在のバージョンで動作を続けます。マイアカウントの「マイノード」にはアップグレードの失敗が表示され、
`cloudme-test-agent status` には `unsafe_bin_dir`（旧バージョンでは `download_failed`）が表示されます。ログには、どのディレクトリが条件を満たしていないかが記録されます。

- **Asuswrt-Merlin** では、アップグレード先は `/jffs/addons/cloudme-test/bin` で、ノードは root として動作します。
  ファームウェアの既定では `/jffs` と `/jffs/addons` の所有者は root、パーミッションは0755で、条件を満たしています。
  `/jffs`、`/jffs/addons`、`/jffs/addons/cloudme-test` のパーミッションを0777や0775に変更したり、所有者を別のユーザーに変更したりしないでください。
<!-- open-source: on -->
- **Docker** では、`-v cmt-data:/data` のように名前付きボリュームを使用してください。コンテナから見えるホスト側のディレクトリの範囲は、マウントポイント以下に限られます。
  チェック対象は、コンテナ内の `/`、`/data`、`/data/bin` です。
  ホストのディレクトリを `/data` にバインドマウントする場合は、そのディレクトリの所有者が root またはコンテナ内でノードを実行するユーザーであり、
  所属グループにもその他のユーザーにも書き込み権限がないことが条件です（0777と0775は認められません）。
  パーミッションが1777の `/tmp` のように、root が所有し、スティッキービットが設定されたディレクトリは例外です。
- **Podman** では、Docker と同じです。root なしの Podman でホストのディレクトリを使う場合、「コンテナ内でノードを実行するユーザー」は、そのユーザーの名前空間内の uid 377 です。
  `podman unshare chown 377:377 <directory>` で、ディレクトリの所有者をこの uid にしてください。
<!-- open-source: end -->
- **OpenWrt** では、init スクリプトが `/tmp/cloudme-test` を作成し、所有者を `cloudme-test` ユーザーに設定します。手動での作業は不要です。
- **Android** では、アップグレード先は `/data/adb/cloudme-test/bin` で、ノードは root として動作します。
  Android の `/data` はシステムユーザー `system`（uid 1000）の所有で、所属グループに書き込み権限があります（0771）。
  これはシステムの既定設定であり、ノードはこのディレクトリに限ってグループの書き込み権限を許容します。
  その他のユーザーが書き込めるディレクトリは引き続き拒否し、`/data` より下の各ディレクトリは上記の条件で確認します。

あるバージョンに問題がある場合、運営側でロールバックできるのは、そのバージョンをインストールしてから7日未満のノードに限られます。
それ以外のノード向けには修正済みの新バージョンを公開します。対象のノードは通常どおり、そのバージョンをインストールします。
