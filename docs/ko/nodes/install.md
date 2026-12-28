---
outline: 2
---
# 노드 설치

[설치 토큰 받기](https://www.cloud.me/ko/account/contribute){.cmt-get-token}

[www.cloud.me](https://www.cloud.me/ko/)에서 회원가입하고 이메일을 인증한 뒤, 내 계정에서 "노드 제공"을 여세요.
[노드 규칙](./rules)을 읽고 동의한 다음 **일회용 설치 토큰**을 받으세요. 토큰은 24시간 동안 유효하며 한 번만 사용할 수 있습니다.
아래 명령의 `YOUR_TOKEN`을 받은 토큰으로 바꾸세요.

<!-- open-source: on -->
노드 소프트웨어는 오픈 소스입니다: [github.com/cloudme-test/agent](https://github.com/cloudme-test/agent)
<!-- open-source: end -->

## 기기에 맞는 설치 방법 선택 {#choose}

| 기기 | 설치 방법 |
|---|---|
| systemd를 사용하는 Linux | [명령 하나로 설치](#linux) |
| apt나 dnf로 관리하려는 Linux | [deb / rpm 패키지](#packages) |
| Docker를 사용하는 기기 | [docker run](#docker) 또는 [Docker Compose](#compose) |
| Podman을 사용하는 기기 | [루트로 실행](#podman) 또는 [루트 없이 실행](#podman-rootless) |
| Mac | [명령 하나로 설치](#macos) | <!-- macos: on -->
| OpenWrt, ImmortalWrt 라우터 | [설치 스크립트](#openwrt) |
| Asuswrt-Merlin을 설치한 ASUS 라우터 | [설치 스크립트](#merlin) |
| 루팅한 Android 휴대전화 | [모듈](#android) |

설치 스크립트는 노드가 처음 연결되면 설정에서 토큰을 삭제합니다. 스크립트가 그 전에
대기를 종료하면 토큰이 남아 있는 위치와 삭제 방법을 안내합니다. 직접 입력한 토큰(패키지, 컨테이너, LuCI 페이지)은
자동으로 삭제되지 않습니다. 아래의 각 방법에 토큰을 삭제하는 단계가 있습니다.

### 기기에 다른 사람의 계정이 있는 경우 {#token-file}

설치 스크립트가 실행되는 동안에는 기기의 모든 사용자가 명령줄을 볼 수 있으며, 여기에는 토큰도 포함됩니다. 로그인할 수 있는 사람이
본인뿐이라면 문제가 되지 않습니다. 다른 사람도 로그인할 수 있다면 본인만 읽을 수 있는 파일에 토큰을 넣으세요. 아래 명령을 실행하고
토큰을 붙여넣은 다음 Enter를 누르고 이어서 Ctrl+D를 누르세요.

```sh
(umask 077; cat > cloudme-token)
```

아래 설치 스크립트의 명령에서 `--token YOUR_TOKEN` 대신 `--token-file cloudme-token`을 쓰고, 설치가 끝나면 파일을 삭제하세요. Linux의 예:

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --token-file cloudme-token
rm cloudme-token
```

## Linux (systemd) {#linux}

root 권한과 systemd가 필요합니다. 에이전트는 전용 사용자 `cloudme-test`로 실행되며 `CAP_NET_RAW` 권한만 부여받습니다.
서명된 패키지로 [자동 업그레이드](./upgrades)합니다.

### 설치 {#linux-install}

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --token YOUR_TOKEN
```

### 확인 {#linux-check}

노드가 연결되면 스크립트가 알려 줍니다. 이후에는 `cloudme-test-agent status`를 실행해 `"connected": true`가 표시되면 온라인 상태입니다.
로그는 `sudo journalctl -u cloudme-test`로 볼 수 있습니다.

### 토큰 삭제 {#linux-token}

스크립트가 자동으로 삭제합니다. 노드가 연결되기 전에 스크립트가 대기를 종료했다면, 노드가 온라인이 된 뒤
`--token YOUR_TOKEN` 없이 설치 명령을 한 번 더 실행하세요.

### 제거 {#linux-uninstall}

노드 식별 정보를 포함한 모든 파일이 삭제됩니다.

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --uninstall
```

### 파일 위치 {#linux-files}

설치 스크립트와 패키지는 다음과 같은 파일 위치를 사용합니다.

- `/etc/cloudme-test/`에는 설정이 저장됩니다. 소유자는 root, 소유 그룹은 `cloudme-test`, 권한은 0750입니다. `agent.conf`와
  `extra-ca.pem`(`--extra-ca` 사용 시)의 소유자는 root이며, 에이전트에는 두 파일에 대한 읽기 권한만 있습니다.
- `/var/lib/cloudme-test/`에는 에이전트가 직접 쓰는 파일이 저장됩니다. 노드 식별 정보를 담은 `identity.json`, 트래픽 카운터,
  `bin/`에 저장되는 새 버전의 프로그램이 여기에 포함됩니다. 에이전트는 여기서 새 버전을 실행하므로 `/var/lib`가 속한 파일 시스템을
  `noexec`로 마운트하면 모든 업그레이드가 실패합니다.
- `/run/cloudme-test/status.json`에는 현재 상태가 저장됩니다.

## deb / rpm 패키지 {#packages}

위의 설치 스크립트와 패키지 중 하나만 사용하세요.

### 설치 {#packages-install}

Debian / Ubuntu

```sh
sudo install -d -m 0755 /etc/apt/keyrings
curl -fsSL https://www.cloud.me/dl/keys/cloudme-test-packages.gpg | sudo tee /etc/apt/keyrings/cloudme-test.gpg >/dev/null
echo "deb [signed-by=/etc/apt/keyrings/cloudme-test.gpg] https://www.cloud.me/dl/apt stable main" | sudo tee /etc/apt/sources.list.d/cloudme-test.list
sudo apt update && sudo apt install cloudme-test-agent
```

RHEL / AlmaLinux / Rocky / Fedora

```sh
sudo curl -fsSL -o /etc/yum.repos.d/cloudme-test.repo https://www.cloud.me/dl/rpm/cloudme-test.repo
sudo dnf install cloudme-test-agent
```

그런 다음 토큰을 추가하고 서비스를 다시 시작하세요. 서비스는 패키지를 설치할 때 이미 시작되었으며, 토큰이 없으면 대기합니다.

```sh
echo 'CMT_TOKEN=YOUR_TOKEN' | sudo tee -a /etc/cloudme-test/agent.conf >/dev/null
sudo systemctl restart cloudme-test
```

### 확인 {#packages-check}

`cloudme-test-agent status`를 실행해 `"connected": true`가 표시되면 온라인 상태입니다. 로그는 `sudo journalctl -u cloudme-test`로 볼 수 있습니다.

### 토큰 삭제 {#packages-token}

내 계정의 "내 노드"에 노드가 표시되면 다음 명령을 실행하세요.

```sh
sudo sed -i '/^CMT_TOKEN=/d' /etc/cloudme-test/agent.conf
```

### 제거 {#packages-uninstall}

노드 식별 정보를 포함한 모든 파일이 삭제됩니다.

Debian / Ubuntu

```sh
sudo apt remove cloudme-test-agent
```

RHEL / AlmaLinux / Rocky / Fedora

```sh
sudo dnf remove cloudme-test-agent
```

<!-- open-source: on -->
## Docker {#docker}

이미지: `ghcr.io/cloudme-test/agent`(amd64, arm64, armv7). 소스 코드: [github.com/cloudme-test/agent](https://github.com/cloudme-test/agent)

### 설치 {#docker-install}

```sh
docker run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=YOUR_TOKEN -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

`--network host`와 `NET_RAW`는 PING과 트레이스라우트에 필요합니다. 컨테이너에서 에이전트는 root 권한 없이 uid 377로 실행되며,
부여받는 권한은 `NET_RAW`뿐입니다. 업그레이드 파일은 `/data` 볼륨에 저장되므로 컨테이너를 다시 만들 때도
기존 이미지를 사용할 수 있습니다. 위의 `cmt-data`처럼 이름을 지정한 볼륨을 사용하세요. 새 볼륨의 소유자는 자동으로 uid 377로 설정됩니다.
호스트 디렉터리를 `/data`에 마운트해야 한다면 먼저 해당 디렉터리에 `sudo chown 377:377`을 실행하세요. 권한을 0777로 설정하지 마세요.
SELinux가 활성화된 호스트에서는 마운트에 `:Z`를 붙이세요(`-v /srv/cloudme-test:/data:Z`).

### 확인 {#docker-check}

```sh
docker exec cloudme-test-agent /usr/bin/cloudme-test-agent status
```

`"connected": true`가 표시되면 온라인 상태입니다. 로그는 `docker logs cloudme-test-agent`로 볼 수 있습니다.

### 토큰 삭제 {#docker-token}

토큰은 컨테이너 설정에 남으며 `docker inspect`로 확인할 수 있습니다. 내 계정에 노드가 표시되면 토큰 없이 컨테이너를 다시 만드세요.
노드 식별 정보는 볼륨에 저장되어 있습니다.

```sh
docker rm -f cloudme-test-agent
docker run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

### 제거 {#docker-uninstall}

볼륨에 노드 식별 정보가 들어 있습니다.

```sh
docker rm -f cloudme-test-agent
docker volume rm cmt-data
```

`--name` 없이 시작한 컨테이너의 이름은 Docker가 정합니다. `docker ps`로 확인한 뒤 `cloudme-test-agent` 대신 그 이름을 쓰세요.

## Docker Compose {#compose}

### 설치 {#compose-install}

다음 내용을 `compose.yaml`로 저장하세요.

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

파일이 있는 디렉터리에서 시작하세요.

```sh
TOKEN=YOUR_TOKEN docker compose up -d
```

Compose는 볼륨 이름을 `<project>_cmt-data`로 짓습니다(`<project>`는 Compose 프로젝트 이름이며 기본값은 디렉터리 이름입니다).
`docker run`이 쓰는 `cmt-data`와는 다른 볼륨이므로, 두 방식을 오가면 새 노드 식별 정보로 시작합니다.

### 확인 {#compose-check}

```sh
docker compose exec agent /usr/bin/cloudme-test-agent status
```

`"connected": true`가 표시되면 온라인 상태입니다. 로그는 `docker compose logs agent`로 볼 수 있습니다.

### 토큰 삭제 {#compose-token}

내 계정에 노드가 표시되면 `TOKEN=...` 없이 같은 명령을 다시 실행하세요. Compose가 토큰 없이 컨테이너를 다시 만들고,
노드 식별 정보는 볼륨에 그대로 남습니다.

```sh
docker compose up -d
```

### 제거 {#compose-uninstall}

같은 디렉터리에서 실행하세요(컨테이너와 볼륨이 삭제되며, 볼륨에 노드 식별 정보가 들어 있습니다).

```sh
docker compose down -v
```

## Podman (루트로 실행) {#podman}

Podman에서도 같은 이미지를 실행합니다. 루트로 실행하면 모든 기능을 쓸 수 있지만, [루트 없이](#podman-rootless) 실행하면 트레이스라우트와 MTR을 실행할 수 없습니다.

### 설치 {#podman-install}

Podman 4.4 이상에서는 Quadlet 파일로 노드를 systemd 서비스로 실행할 수 있습니다. 먼저 root만 읽을 수 있는 파일에 토큰을 저장하세요.

```sh
sudo install -d -m 0755 /etc/cloudme-test
sudo install -m 0600 /dev/null /etc/cloudme-test/agent.env
echo 'TOKEN=YOUR_TOKEN' | sudo tee /etc/cloudme-test/agent.env >/dev/null
```

다음 내용을 `/etc/containers/systemd/cloudme-test-agent.container`로 저장하세요.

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

그런 다음 시작하세요.

```sh
sudo systemctl daemon-reload
sudo systemctl start cloudme-test-agent
```

`[Install]` 섹션 덕분에 노드는 부팅할 때마다 자동으로 시작됩니다(Quadlet이 생성한 서비스에는 `systemctl enable`을 쓸 수 없습니다).
업그레이드 후에는 에이전트가 종료되고 systemd가 새 버전으로 다시 시작하며, 새 버전은 `cmt-data` 볼륨에 저장됩니다.

### 확인 {#podman-check}

```sh
sudo podman exec cloudme-test-agent /usr/bin/cloudme-test-agent status
```

`"connected": true`가 표시되면 온라인 상태입니다. 로그는 `sudo journalctl -u cloudme-test-agent`로 볼 수 있습니다.

### 토큰 삭제 {#podman-token}

내 계정에 노드가 표시되면 토큰을 지우고 다시 시작하세요(노드 식별 정보는 볼륨에 저장됩니다).

```sh
sudo sed -i '/^TOKEN=/d' /etc/cloudme-test/agent.env
sudo systemctl restart cloudme-test-agent
```

### 제거 {#podman-uninstall}

볼륨에 노드 식별 정보가 들어 있습니다.

```sh
sudo systemctl stop cloudme-test-agent
sudo rm /etc/containers/systemd/cloudme-test-agent.container /etc/cloudme-test/agent.env
sudo systemctl daemon-reload
sudo podman volume rm cmt-data
```

### systemd 없이 실행 {#podman-single}

systemd 없이도 Docker와 같은 옵션을 쓴 명령 하나로 실행할 수 있습니다. 업그레이드 후에는 컨테이너가 다시 시작되지만,
시스템을 재부팅한 뒤에는 자동으로 시작되지 않습니다.

```sh
sudo podman run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=YOUR_TOKEN -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

제거하려면 다음 명령을 실행하세요.

```sh
sudo podman rm -f cloudme-test-agent
sudo podman volume rm cmt-data
```

## Podman (루트 없이 실행, 기능 제한) {#podman-rootless}

root 권한이 없는 사용자도 노드를 실행할 수 있지만 기능이 줄어듭니다. **트레이스라우트와 MTR을 실행할 수 없으며**(루트 없는 Podman은 raw 소켓을 제공하지 않습니다),
PING은 커널이 컨테이너의 그룹에 ping 소켓 사용을 허용할 때만 동작합니다. 다음 명령으로 확인하세요.

```sh
sysctl net.ipv4.ping_group_range
```

두 숫자에는 컨테이너가 호스트에서 사용하는 그룹이 포함되어야 합니다. `0 2147483647`은 모든 그룹을 포함합니다.
`1 0`(그룹 없음)으로 출력되면 다음과 같이 허용하세요.

```sh
echo 'net.ipv4.ping_group_range = 0 2147483647' | sudo tee /etc/sysctl.d/90-cloudme-test-ping.conf
sudo sysctl --system
```

### 설치 {#podman-rootless-install}

해당 사용자로 같은 Quadlet 유닛 옆인 `~/.config/containers/systemd/`에 토큰을 저장하세요. 다른 점은 토큰 파일뿐입니다.

```sh
mkdir -p ~/.config/containers/systemd
cd ~/.config/containers/systemd
install -m 0600 /dev/null cloudme-test-agent.env
echo 'TOKEN=YOUR_TOKEN' > cloudme-test-agent.env
```

다음 내용을 `~/.config/containers/systemd/cloudme-test-agent.container`로 저장하세요.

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

디렉터리를 붙이지 않은 `EnvironmentFile`은 유닛 파일 옆에 있는 파일을 가리킵니다. 서비스를 시작하고, 로그아웃한 뒤와 재부팅한 뒤에도 계속 실행되게 하세요.

```sh
systemctl --user daemon-reload
systemctl --user start cloudme-test-agent
sudo loginctl enable-linger "$USER"
```

`sudo loginctl enable-linger`와, 위 확인에서 필요하다고 나온 경우의 `net.ipv4.ping_group_range` 설정은 관리자 권한이 필요한 일회성 단계입니다.
`systemctl --user`는 그 사용자 본인의 로그인 세션에서 실행해야 하며, `su`나 `sudo -u`를 거친 뒤에는 그 사용자의 systemd에 연결할 수 없습니다.

이름을 지정한 볼륨 대신 호스트 디렉터리를 쓰려면 그 디렉터리가 해당 사용자의 네임스페이스 안에서 uid 377의 소유여야 합니다.
해당 사용자로 `podman unshare chown 377:377 <directory>`를 실행하세요(그냥 `chown 377:377`을 실행하면 다른 사용자의 소유가 됩니다).
SELinux가 활성화된 호스트에서는 `:Z`를 붙이세요(`Volume=/srv/cloudme-test:/data:Z`).

### 확인 {#podman-rootless-check}

```sh
podman exec cloudme-test-agent /usr/bin/cloudme-test-agent status
```

`"connected": true`가 표시되면 온라인 상태입니다. 로그는 `journalctl --user -u cloudme-test-agent`로 볼 수 있습니다.

내 계정의 "내 노드"에는 이 노드가 트레이스라우트와 MTR을 실행할 수 없다고 표시됩니다. [루트로 실행](#podman)하면 이 두 가지도 쓸 수 있습니다.

### 토큰 삭제 {#podman-rootless-token}

내 계정에 노드가 표시되면 토큰을 지우고 다시 시작하세요.

```sh
sed -i '/^TOKEN=/d' ~/.config/containers/systemd/cloudme-test-agent.env
systemctl --user restart cloudme-test-agent
```

### 제거 {#podman-rootless-uninstall}

해당 사용자로 실행하세요. 볼륨에 노드 식별 정보가 들어 있습니다.

```sh
systemctl --user stop cloudme-test-agent
rm ~/.config/containers/systemd/cloudme-test-agent.container ~/.config/containers/systemd/cloudme-test-agent.env
systemctl --user daemon-reload
podman volume rm cmt-data
```

<!-- open-source: end -->

<!-- macos: on -->
## macOS {#macos}

Mac mini처럼 항상 켜 두는 Mac용입니다. macOS 13 이상이 필요하며 Apple Silicon과 Intel 프로세서를 지원합니다. 설치 스크립트가 하는 일, 잠자기, VPN,
개인정보는 [macOS 노드](./macos)를 참조하세요.

### 설치 {#macos-install}

터미널을 열어 명령을 붙여 넣고, 암호를 물으면 이 Mac의 관리자 암호를 입력하세요(입력하는 글자는 표시되지 않습니다).

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --token YOUR_TOKEN
```

관리자 권한은 설치 스크립트에만 필요합니다. 노드는 관리자 권한이 없는 전용 계정으로 실행되며, 서명된 패키지로 [자동 업그레이드](./upgrades)합니다.

### VPN을 우회하여 설치 {#macos-real-line}

이 명령으로 설치하면 VPN 앱이 켜져 있어도 노드가 Mac 자체의 회선과 공인 IP 주소를 사용합니다. 회사나 학교의 VPN에는 사용하지 마세요.
우회할 수 있는 VPN은 [VPN 및 프록시 앱](./macos#real-line)을 참조하세요.

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --token YOUR_TOKEN --real-line
```

이미 노드를 운영 중인 Mac에서는 `--token YOUR_TOKEN`을 빼고 실행하세요. 설치 프로그램을 다시 실행해도 이 설정은 유지됩니다.
설정을 끄려면 다음 명령을 실행하세요. 토큰은 필요 없으며 노드와 다른 설정은 그대로 남습니다.

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --no-real-line
```

### 확인 {#macos-check}

노드가 연결되면 스크립트가 알려 줍니다. 이후에는 다음 명령으로 확인하세요.

```sh
/Library/cloudme-test/bin/cloudme-test-agent status
```

`"connected": true`가 표시되면 온라인 상태입니다. 로그는 `/private/var/log/cloudme-test/agent.log`에 있습니다.

### 토큰 삭제 {#macos-token}

스크립트가 자동으로 삭제합니다. 노드가 연결되기 전에 스크립트가 대기를 종료했다면, 노드가 온라인이 된 뒤
`--token YOUR_TOKEN` 없이 설치 명령을 한 번 더 실행하세요.

### 제거 {#macos-uninstall}

노드 식별 정보를 포함한 모든 파일과 서비스, 전용 계정이 삭제됩니다. Mac의 터미널에서 직접 실행하세요.
계정을 삭제하므로 macOS가 터미널이 컴퓨터를 관리하도록 허용할지 묻습니다. "허용"을 클릭하세요.

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --uninstall
```
<!-- macos: end -->

## OpenWrt {#openwrt}

### 설치 {#openwrt-install}

OpenWrt 21.02만 해당됩니다. 라우터가 재시작 없이 24일 넘게 가동되었다면 노드를 설치하거나, 노드 패키지를 직접(opkg 또는 LuCI로) 업데이트하거나, 노드 설정을 변경하기 전에 라우터를 재시작하세요. 그러지 않으면 이 버전에서는 노드를 시작할 수 없습니다. OpenWrt 22.03 이상은 영향을 받지 않습니다.

노드 패키지가 v2.4.1 이상이면 이런 라우터에서 LuCI나 `reload`로 새 설정을 적용해도 실행 중인 노드가 중지되지 않으며, 새 설정은 라우터를 재시작한 후에 적용됩니다. 노드의 자동 업그레이드는 패키지를 업데이트하지 않습니다. [업데이트하는 방법](./upgrades#openwrt-package)을 참고하세요.

SSH로 라우터에 접속해 root로 실행하세요.

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --token YOUR_TOKEN
```

스크립트는 여유 공간에 따라 플래시에 저장되는 빌드와 부팅할 때마다 메모리로 다운로드하는 빌드 중 하나를 선택합니다.
`--mode flash` 또는 `--mode tmp`로 빌드를 직접 지정할 수 있으며, `--luci`를 추가하면 LuCI 설정 페이지도 설치됩니다. 에이전트는
ujail에서 전용 사용자 `cloudme-test`로 실행되며 `CAP_NET_RAW` 권한만 부여받습니다. 메모리에서 실행되는 빌드는 부팅 시 프로그램을
다운로드할 때마다 릴리스 서명을 검증합니다.

### 확인 {#openwrt-check}

```sh
cat /tmp/cloudme-test/status.json
```

`"connected": true`가 표시되면 온라인 상태입니다. 로그는 `logread -e cloudme-test`로 볼 수 있습니다. `--luci`로 설치했다면 LuCI의 "서비스 > Cloud.me Test"에서도 확인할 수 있습니다.

### 토큰 삭제 {#openwrt-token}

스크립트가 자동으로 삭제합니다. 노드가 연결되기 전에 스크립트가 대기를 종료했거나 LuCI 페이지에서 토큰을 입력했다면(입력란을 비울 때까지 남아 있습니다) 다음 명령을 실행하세요.

```sh
uci delete cloudme-test.main.token
uci commit cloudme-test
/etc/init.d/cloudme-test reload
```

### 제거 {#openwrt-uninstall}

패키지, 피드와 해당 키, 모든 파일이 삭제됩니다.

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --uninstall
```

## Asuswrt-Merlin {#merlin}

### 설치 {#merlin-install}

라우터의 관리자 계정으로 SSH에 접속해 실행하세요. 라우터는 ARMv7 또는 ARM64여야 하며 JFFS가 켜져 있어야 합니다
(Administration > System > Persistent JFFS2 partition).

```sh
curl -fsSL https://www.cloud.me/dl/merlin/install.sh | sh -s -- --token YOUR_TOKEN
```

Asuswrt-Merlin 펌웨어에는 애드온을 위한 전용 사용자 계정과 권한 분리가 없어 에이전트가 root로 실행됩니다.
`/jffs`의 권한을 완화하지 말고 펌웨어에서 설정한 소유자와 권한(root, 0755)을 그대로 유지하세요.

### 확인 {#merlin-check}

```sh
/jffs/addons/cloudme-test/cloudme-test.sh status
```

`"connected": true`가 표시되면 온라인 상태입니다. 로그는 `/tmp/cloudme-test/agent.log`에 있습니다.

### 토큰 삭제 {#merlin-token}

스크립트가 자동으로 삭제합니다. 노드가 연결되기 전에 스크립트가 대기를 종료했다면, 노드가 온라인이 된 뒤
`--token YOUR_TOKEN` 없이 설치 명령을 한 번 더 실행하세요.

### 제거 {#merlin-uninstall}

모든 파일과, 부팅할 때 노드를 시작하는 `/jffs/scripts/services-start`의 줄이 삭제됩니다.

```sh
curl -fsSL https://www.cloud.me/dl/merlin/install.sh | sh -s -- --uninstall
```

## Android 휴대전화(루팅 필요) {#android}

모바일 데이터 네트워크를 측정하는 데 사용합니다. Magisk, KernelSU 또는 APatch로 루팅한 Android 8.0 이상 휴대전화가 필요합니다.

설정, 배터리, 트래픽, DNS, 알려진 문제는 [Android 노드](./android)를 참조하세요.

### 설치 {#android-install}

1. [cloudme-test-android.zip](https://www.cloud.me/dl/android/cloudme-test-android.zip) 모듈을 다운로드하세요.
   Magisk(또는 KernelSU, APatch)의 "모듈"에서 저장소에 있는 파일을 설치한 뒤 휴대전화를 다시 시작하세요.
   모듈에는 arm64 및 armv7용 프로그램이 들어 있습니다. 설치 프로그램은 휴대전화의 CPU에 맞는 프로그램만 남기고
   패키지에 포함된 체크섬으로 검증합니다.
   Magisk는 모듈 서명을 검증하지 않으므로 다운로드한 뒤 ZIP 파일의 SHA-256 값(`sha256sum cloudme-test-android.zip`)을 [SHA256SUMS](https://www.cloud.me/dl/android/SHA256SUMS)에 나온 값과 비교하세요.
2. 다음 두 방법 중 하나로 휴대전화를 계정에 연결하세요.
   - **토큰 파일**을 사용하려면 내 계정에서 설치 토큰을 받은 뒤 "토큰 파일 다운로드"를 누르세요. 브라우저가
     `cloudme-test-token.txt`를 휴대전화의 "다운로드" 폴더에 저장합니다. 모듈은 휴대전화가 부팅될 때 파일을 읽고 이후에도 주기적으로 읽습니다.
     Magisk에서 모듈의 "작업" 버튼을 눌러도 파일을 읽습니다. 파일에는 설치 토큰이 정확히 하나만 있어야 하며,
     모듈은 내용과 관계없이 파일을 읽는 즉시 삭제합니다. "모든 파일 액세스" 권한이 있는 앱은 "다운로드" 폴더의
     파일을 읽을 수 있습니다. 토큰은 24시간 동안 유효하며 한 번만 사용할 수 있습니다. 이 점이 걱정되면 아래 명령어를 사용하세요.
   - **root 셸**(Termux에서 `su` 또는 컴퓨터에서 `adb shell su`)에서 다음 명령어를 실행하세요.

     ```sh
     su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh bind YOUR_TOKEN'
     ```

### 확인 {#android-check}

Magisk에서 모듈의 "작업" 버튼을 누르거나 다음 명령을 실행하세요.

```sh
su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh status'
```

### 토큰 삭제 {#android-token}

모듈이 자동으로 삭제합니다. 노드가 연결되거나 중앙 서버가 토큰을 거부하면 설정에서 토큰이 삭제됩니다.

### 제거 {#android-uninstall}

Magisk에서 모듈을 삭제하고 휴대전화를 다시 시작하세요. 노드의 식별 정보를 포함해 `/data/adb/cloudme-test` 전체가 삭제됩니다.

## 설치 후 {#after-installing}

- 내 계정의 "내 노드"에서 노드를 확인할 수 있습니다. 새 노드는 **1시간 동안 시험 운영**되며 자동 심사를 받습니다. 심사를
  통과한 노드는 관찰 기간 동안 실제 작업을 수행합니다. 이 기간에 획득한 크레딧은 관찰 기간이
  끝나면 지급됩니다([노드 규칙](./rules) 참조).
- 일일 및 월간 트래픽 한도와 작업 시간을 설정할 수 있습니다. 언제든지 일시 중지하거나 제거할 수 있으며, 제거하면 모든 파일이 삭제됩니다.
- 노드는 아웃바운드 연결만 맺으며 어떤 포트에서도 수신 대기하지 않습니다.
- 노드 제공을 그만두려면 먼저 기기에서 노드를 제거한 다음, 내 계정의 "내 노드"에서 그 노드를 삭제하세요. 삭제한 노드는 목록에서 사라지고
  더 이상 작업을 받거나 다시 연결할 수 없습니다. 정산 대기 중인 크레딧은 평소대로 검증합니다. 같은 기기에서 노드를 다시 실행하려면 새 토큰이 필요합니다.

## 자동 업그레이드 {#automatic-upgrades}

노드는 새 버전의 서명을 검증한 뒤 자동으로 설치합니다. "내 노드"에 업그레이드가 실패로 표시되거나 직접 만든 디렉터리를 마운트하려면
[업그레이드와 디렉터리 권한](./upgrades)을 참조하세요.
