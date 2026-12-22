# 노드 설치

[www.cloud.me](https://www.cloud.me/)에서 회원가입하고 이메일을 인증한 뒤, 내 계정에서 "노드 기여"를 여세요.
[노드 규칙](./rules)을 읽고 동의한 다음 **일회용 설치 토큰**을 받으세요. 토큰은 24시간 동안 유효하며 한 번만 사용할 수 있습니다.
설치 스크립트(Linux, OpenWrt, Merlin)는 노드가 처음 연결되면 설정에서 토큰을 삭제합니다. 스크립트가 그 전에
대기를 종료하면 토큰이 남아 있는 위치와 삭제 방법을 안내합니다. 설정에 직접 입력한 토큰
(deb / rpm 패키지, LuCI 페이지)은 자동으로 삭제되지 않습니다. 아래 각 절에서 토큰의 저장 위치와
삭제 방법을 확인하세요.

## Linux (systemd) {#linux-systemd}

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --token YOUR_TOKEN
```

설치에는 root 권한과 systemd가 필요합니다. 에이전트는 전용 사용자 `cloudme-test`로 실행되며 `CAP_NET_RAW` 권한만 부여받습니다.
에이전트는 서명된 패키지로 자동 업그레이드합니다. 제거하려면 다음 명령을 실행하세요.

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --uninstall
```

설치 스크립트와 패키지는 다음과 같은 파일 위치를 사용합니다.

- `/etc/cloudme-test/`에는 설정이 저장됩니다. 소유자는 root, 소유 그룹은 `cloudme-test`, 권한은 0750입니다. `agent.conf`와
  `extra-ca.pem`(`--extra-ca` 사용 시)의 소유자는 root이며, 에이전트에는 두 파일에 대한 읽기 권한만 있습니다.
- `/var/lib/cloudme-test/`에는 에이전트가 직접 쓰는 파일이 저장됩니다. 노드 식별 정보를 담은 `identity.json`, 트래픽 카운터,
  `bin/`에 저장되는 새 버전의 프로그램이 여기에 포함됩니다. 에이전트는 여기서 새 버전을 실행하므로 `/var/lib`가 속한 파일 시스템을
  `noexec`로 마운트하면 모든 업그레이드가 실패합니다.
- `/run/cloudme-test/status.json`에는 현재 상태가 저장됩니다.

### 패키지 저장소 (deb / rpm) {#package-repositories-deb-rpm}

패키지로도 설치할 수 있습니다. 위의 한 줄 설치 스크립트와 패키지 중 하나만 사용하세요.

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

그런 다음 `/etc/cloudme-test/agent.conf`에 `CMT_TOKEN=YOUR_TOKEN`을 한 줄로 추가하고
`sudo systemctl restart cloudme-test`를 실행하세요. 패키지를 설치하면 서비스가 활성화되고 시작되며, 토큰이 없으면 대기합니다.
추가한 줄은 자동으로 삭제되지 않습니다. 내 계정의 "내 노드"에 노드가 표시되면
`sudo sed -i '/^CMT_TOKEN=/d' /etc/cloudme-test/agent.conf`로 해당 줄을 삭제하세요.

패키지로 설치해도 에이전트는 서명을 검증해 자동으로 업그레이드합니다. 새 버전은 apt / dnf를 거치지 않고 `/var/lib/cloudme-test/bin`에
다운로드한 뒤 그곳에서 실행하므로, 이 경우에도 `/var/lib`를 `noexec`로 마운트하면 안 됩니다. apt / dnf로 패키지를
업그레이드하면 `/usr/bin/cloudme-test-agent`가 교체됩니다. 에이전트는 두 버전 중 더 최신 버전을 실행합니다.

<!-- open-source: on -->
## Docker {#docker}

```sh
docker run -d --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=YOUR_TOKEN -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

`--network host`와 `NET_RAW`는 PING과 트레이스라우트에 필요합니다. 컨테이너에서 에이전트는 root 권한 없이 uid 377로 실행되며,
부여받는 권한은 `NET_RAW`뿐입니다. 업그레이드 파일은 `/data` 볼륨에 저장되므로 컨테이너를 다시 만들 때도
기존 이미지를 사용할 수 있습니다. 위의 `cmt-data`처럼 이름을 지정한 볼륨을 사용하세요. 새 볼륨의 소유자는 자동으로 uid 377로 설정됩니다.
호스트 디렉터리를 `/data`에 마운트해야 한다면 먼저 해당 디렉터리에 `sudo chown 377:377`을 실행하세요. 권한을 0777로 설정하지 마세요.
SELinux가 활성화된 호스트에서는 마운트에 `:Z`를 붙이세요(`-v /srv/cloudme-test:/data:Z`).

토큰은 컨테이너 설정에 남으며 `docker inspect`로 확인할 수 있습니다. 내 계정에 노드가 표시되면
`-e TOKEN`을 빼고 컨테이너를 다시 만드세요(노드 식별 정보는 볼륨에 저장됩니다). `docker rm -f <container>`를 실행한 다음
위 명령에서 `-e TOKEN=...`을 빼고 실행하세요.

### Docker Compose {#docker-compose}

같은 설정을 `compose.yaml`로 작성하면 다음과 같습니다.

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

파일이 있는 디렉터리에서 `TOKEN=YOUR_TOKEN docker compose up -d`로 시작하세요. 내 계정에 노드가 표시되면
`TOKEN=...` 없이 `docker compose up -d`를 다시 실행하세요. Compose가 토큰 없이 컨테이너를 다시 만들고,
노드 식별 정보는 볼륨에 그대로 남습니다.

Compose는 볼륨 이름을 `<project>_cmt-data`로 짓습니다(`<project>`는 Compose 프로젝트 이름이며 기본값은 디렉터리 이름입니다).
`docker run`이 쓰는 `cmt-data`와는 다른 볼륨이므로, 두 방식을 오가면 새 노드 식별 정보로 시작합니다.
제거하려면 같은 디렉터리에서 `docker compose down -v`를 실행하세요
(컨테이너와 볼륨이 삭제되며, 볼륨에 노드 식별 정보가 들어 있습니다).

## Podman {#podman}

Podman에서도 같은 이미지를 실행합니다. 루트로 실행하면 모든 기능을 쓸 수 있지만, 루트 없이 실행하면 트레이스라우트와 MTR을 실행할 수 없습니다.

### 루트로 실행(권장) {#podman-rootful}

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
내 계정에 노드가 표시되면 토큰을 지우고 다시 시작하세요(노드 식별 정보는 볼륨에 저장됩니다).

```sh
sudo sed -i '/^TOKEN=/d' /etc/cloudme-test/agent.env
sudo systemctl restart cloudme-test-agent
```

systemd 없이도 Docker와 같은 옵션을 쓴 명령 하나로 실행할 수 있습니다. 업그레이드 후에는 컨테이너가 다시 시작되지만,
시스템을 재부팅한 뒤에는 자동으로 시작되지 않습니다.

```sh
sudo podman run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=YOUR_TOKEN -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

제거하려면 `sudo systemctl stop cloudme-test-agent`를 실행하고, 파일 두 개(`/etc/containers/systemd/cloudme-test-agent.container`와
`/etc/cloudme-test/agent.env`)를 삭제한 다음 `sudo systemctl daemon-reload`를 실행하세요. 마지막으로 `sudo podman volume rm cmt-data`를 실행합니다
(이 볼륨에 노드 식별 정보가 들어 있습니다).

### 루트 없이 실행(기능 제한) {#podman-rootless}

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

내 계정에 노드가 표시되면 토큰을 지우고(`sed -i '/^TOKEN=/d' ~/.config/containers/systemd/cloudme-test-agent.env`)
`systemctl --user restart cloudme-test-agent`를 실행하세요. 내 계정의 "내 노드"에는 이 노드가 트레이스라우트와 MTR을 실행할 수 없다고 표시됩니다.
위처럼 루트로 실행하면 이 두 가지도 쓸 수 있습니다.

이름을 지정한 볼륨 대신 호스트 디렉터리를 쓰려면 그 디렉터리가 해당 사용자의 네임스페이스 안에서 uid 377의 소유여야 합니다.
해당 사용자로 `podman unshare chown 377:377 <directory>`를 실행하세요(그냥 `chown 377:377`을 실행하면 다른 사용자의 소유가 됩니다).
SELinux가 활성화된 호스트에서는 `:Z`를 붙이세요(`Volume=/srv/cloudme-test:/data:Z`).

제거하려면 그 사용자로 `systemctl --user stop cloudme-test-agent`를 실행하고, 파일 두 개
(`~/.config/containers/systemd/cloudme-test-agent.container`와 `~/.config/containers/systemd/cloudme-test-agent.env`)를
삭제한 다음 `systemctl --user daemon-reload`를 실행하세요. 마지막으로 `podman volume rm cmt-data`를 실행합니다
(이 볼륨에 노드 식별 정보가 들어 있습니다).

<!-- open-source: end -->

## OpenWrt {#openwrt}

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --token YOUR_TOKEN
```

스크립트는 여유 공간에 따라 플래시에 저장되는 빌드와 부팅할 때마다 메모리로 다운로드하는 빌드 중 하나를 선택합니다.
`--mode flash` 또는 `--mode tmp`로 빌드를 직접 지정할 수 있으며, `--luci`를 추가하면 LuCI 설정 페이지도 설치됩니다. 에이전트는
ujail에서 전용 사용자 `cloudme-test`로 실행되며 `CAP_NET_RAW` 권한만 부여받습니다. 메모리에서 실행되는 빌드는 부팅 시 프로그램을
다운로드할 때마다 릴리스 서명을 검증합니다.

토큰은 `/etc/config/cloudme-test`에 저장됩니다(권한은 0600이며 root만 읽을 수 있습니다). LuCI 페이지에서 입력한 토큰은
입력란을 비우거나 `uci delete cloudme-test.main.token; uci commit cloudme-test`를 실행할 때까지 남아 있습니다.

## Asuswrt-Merlin {#asuswrt-merlin}

```sh
curl -fsSL https://www.cloud.me/dl/merlin/install.sh | sh -s -- --token YOUR_TOKEN
```

Asuswrt-Merlin 펌웨어에는 애드온을 위한 전용 사용자 계정과 권한 분리가 없어 에이전트가 root로 실행됩니다.
`/jffs`의 권한을 완화하지 말고 펌웨어에서 설정한 소유자와 권한(root, 0755)을 그대로 유지하세요.

## Android 휴대전화(루팅 필요)

모바일 데이터 네트워크를 측정하는 데 사용합니다. Magisk, KernelSU 또는 APatch로 루팅한 Android 8.0 이상 휴대전화가 필요합니다.

Android 노드는 v2.0.0부터 안정 버전 채널에서 제공됩니다. 그 전에는 베타 채널에서 제공되었으며, 모듈이 `agent.conf`에 `CMT_CHANNEL=beta`를 기록하고 바로 윗줄에 `# CMT_CHANNEL_SET_BY=installer`를 추가했습니다. v2.0.0 이상의 모듈은 이 두 줄을 삭제합니다. 이전 모듈을 설치했다면 모듈을 다시 다운로드하여 덮어 설치하세요. 휴대전화는 기존 노드로 그대로 유지됩니다. `agent.conf`에서 채널을 직접 설정한 경우에는 해당 설정이 유지됩니다.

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

   노드가 연결되거나 중앙 서버가 토큰을 거부하면 설정에서 토큰이 삭제됩니다.

노드는 root로 실행되며 모든 파일은 root만 접근할 수 있는 `/data/adb/cloudme-test`에 저장됩니다.
따라서 모듈을 업데이트해도 노드의 식별 정보는 유지됩니다.

- `module.conf`는 모듈 설정입니다. `ONLY_CELLULAR=1`(기본값)이면 노드는 모바일 데이터에서만 작동합니다.
  Wi-Fi에 연결되면 정지하고 모바일 데이터로 돌아오면 다시 시작합니다. 집에서 이미 다른 노드(라우터, 컴퓨터 또는
  다른 휴대전화)가 작동 중이면 기본값을 유지하세요. `ONLY_CELLULAR=0`으로 설정하면 휴대전화가 집 Wi-Fi에서
  그 노드와 IPv4 주소를 공유하게 되며, 같은 IPv4 주소를 사용하는 두 노드는 수동 심사 대상이 됩니다.
  `WAKELOCK=charging`(기본값)이면 충전 중에 휴대전화가 깨어 있는 상태를 유지합니다. `always`는 항상 이 상태를
  유지해 배터리를 더 많이 사용합니다. `off`는 이 상태를 유지하지 않으므로 화면이 꺼지면 노드가 오프라인 상태가 됩니다.
  설정을 변경한 후 `su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh restart'`를 실행하세요.
- `agent.conf`와 `identity.json`에는 노드 설정과 식별 정보가, `run/`에는 상태와 로그(`agent.log`,
  `supervisor.log`)가, `bin/`에는 자동 업그레이드로 다운로드한 프로그램이 저장됩니다.

충전하지 않을 때 화면이 꺼지면 휴대전화는 평소처럼 잠자기 상태가 됩니다. v2.0.0부터 노드는 연결을 유지하기 위해
약 25초마다 휴대전화를 잠깐 깨우고 테스트를 실행할 때도 깨우므로 온라인 상태를 유지합니다.
이전 버전은 이 시간의 대부분 동안 오프라인이었습니다. 이 동작은 배터리를 조금 사용합니다.
`WAKELOCK=off`로 설정하면 노드가 휴대전화를 깨우지 않으며, 휴대전화가 잠자기 상태가 될 때마다 오프라인이 됩니다.
`WAKELOCK=always`로 설정하면 휴대전화가 전혀 잠자기 상태가 되지 않으므로 배터리 소모가 눈에 띄게 늘어납니다.

상태를 확인하려면 Magisk에서 모듈의 "작업" 버튼을 누르거나
`su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh status'`를 실행하세요.
`network:` 줄 끝의 `private_dns=`는 휴대전화가 현재 이 네트워크에서
비공개 DNS를 사용 중인지(`off`, `opportunistic`, `hostname`) 보여 주는
값이며, 설정값과 구별됩니다. "자동"으로 설정한 경우 네트워크의 DNS
서버가 DNS over TLS를 지원하지 않는 동안에는 `off`로 표시됩니다.

모듈을 업그레이드해도 `/data/adb/cloudme-test/module.conf`는 사용자가
수정한 내용까지 그대로 유지됩니다. 이 파일은 모듈을 처음 설치할 때만
해당 경로에 복사됩니다. 새 버전의 설정과 참고 사항은 모듈에 포함된 사본인
`/data/adb/modules/cloudme-test/module.conf`에 있습니다.

Android 노드의 기본 월간 트래픽 한도는 **2 GB**입니다. 내 계정의 "내 노드"에서 최대 30 GB까지 변경할 수 있습니다.
기본적으로 일일 한도는 없습니다.

노드는 현재 네트워크(통신사)의 DNS 서버로 이름을 해석하며 휴대전화의 "비공개 DNS"는 사용하지 않습니다.
어떤 모드로 설정해도 마찬가지입니다. "비공개 DNS 제공업체 호스트 이름" 모드에서도 노드 자체의 이름 해석과
"노드 리졸버"를 사용하는 DNS 테스트는 비공개 DNS 서버 대신 네트워크의 DNS 서버를 사용합니다.
그중 현재 네트워크에 라우팅 경로가 있는 서버만 사용합니다(IPv4 전용 모바일 네트워크에서 통신사가 IPv6 DNS
서버를 목록 앞에 두어도 이름을 해석할 수 있습니다). 한 서버에 도달할 수 없으면 다음 서버에 질의하며,
노드 자체의 이름 해석에서는 응답하지 않는 서버도 건너뜁니다.
네트워크에서 DNS 서버를 제공하지 않거나 제공한 서버 중 어느 것도 응답하지 않으면 노드 자체가 중앙 서버에
연결할 때만 공용 리졸버(223.5.5.5, 1.1.1.1)를 사용합니다. 측정에는 이 대체 리졸버를 사용하지 않습니다.

제거하려면 Magisk에서 모듈을 삭제하고 휴대전화를 다시 시작하세요. 노드의 식별 정보를 포함해 `/data/adb/cloudme-test` 전체가
삭제됩니다. 그다음 내 계정에서 해당 노드를 삭제하세요.

### 알려진 문제(Android) {#known-issues-android}

- 통신사의 DNS 서버를 하나도 사용할 수 없으면 노드 자체의 이름 해석에 2분 동안 공용 리졸버를 사용합니다. 공용 리졸버를
  차단하는 네트워크에서는 재연결에 최대 2분이 더 걸릴 수 있으며, 휴대전화가 잠자기 상태일 때는 그보다 더 오래 걸릴 수 있습니다.

## 설치 후 {#after-installing}

- 내 계정의 "내 노드"에서 노드를 확인할 수 있습니다. 새 노드는 **1시간 동안 시험 가동**되며 자동 심사를 받습니다. 심사를
  통과한 노드는 72시간의 관찰 기간 동안 실제 작업을 수행합니다. 이 기간에 획득한 크레딧은 관찰 기간이
  끝나면 지급됩니다([노드 규칙](./rules) 참조).
- 일일 및 월간 트래픽 한도와 운영 시간대를 설정할 수 있습니다. 언제든지 일시 중지하거나 제거할 수 있으며, 제거하면 모든 파일이 삭제됩니다.
- 노드는 아웃바운드 연결만 맺으며 어떤 포트에서도 수신 대기하지 않습니다.

## 자동 업그레이드 {#automatic-upgrades}

노드는 새 버전을 다운로드하고 서명을 검증한 뒤 자동으로 설치합니다. 업그레이드된 프로그램을 실행하려면 루트 디렉터리부터
업그레이드 디렉터리까지 모든 디렉터리의 소유자가 root 또는 노드를 실행하는 사용자여야 하며, 소유 그룹과 기타 사용자에게는
쓰기 권한이 없어야 합니다. 단, 업그레이드 디렉터리의 상위 디렉터리에는 root가 소유하고 스티키 비트가 설정된
`/tmp` 같은 디렉터리도 허용됩니다. 요건을 충족하지 못하면 새 버전을 설치하거나 실행하지 않고
현재 버전을 계속 실행합니다. 내 계정의 "내 노드"에는 업그레이드가 실패로 표시됩니다.
`cloudme-test-agent status`의 출력에는 `unsafe_bin_dir`(이전 버전에서는 `download_failed`)가 표시되며, 로그에는 안전하지 않은 디렉터리의 이름이 기록됩니다.

- **Asuswrt-Merlin**의 업그레이드 디렉터리는 `/jffs/addons/cloudme-test/bin`이며, 노드는 root로 실행됩니다. 펌웨어 기본 설정에서
  `/jffs`와 `/jffs/addons`는 root 소유이고 권한이 0755로 설정되어 있어 요건을 충족합니다. `/jffs`,
  `/jffs/addons`, `/jffs/addons/cloudme-test`의 권한을 0777이나 0775로 바꾸거나 소유자를 다른 사용자로 변경하지 마세요.
<!-- open-source: on -->
- **Docker**에서는 `-v cmt-data:/data`처럼 이름을 지정한 볼륨을 사용하세요. 컨테이너에서는 마운트 지점만 보이고
  호스트의 상위 디렉터리는 보이지 않으므로, 검사 대상은 컨테이너 내부의 `/`, `/data`, `/data/bin`입니다. 호스트
  디렉터리를 `/data`에 바인드 마운트할 경우 해당 디렉터리는 root 또는 컨테이너에서 노드를 실행하는 사용자의 소유여야 하며,
  소유 그룹과 기타 사용자에게 쓰기 권한이 없어야 합니다(0777과 0775는 허용되지 않습니다). 단, 스티키 비트가 설정된
  root 소유 디렉터리(권한이 1777인 `/tmp` 등)는 예외입니다.
- **Podman**에서는 Docker와 같습니다. 루트 없는 Podman에서 호스트 디렉터리를 마운트할 때 "컨테이너에서 노드를 실행하는 사용자"는
  해당 사용자의 네임스페이스 안의 uid 377입니다. `podman unshare chown 377:377 <directory>`로 디렉터리를 이 uid의 소유로 만드세요.
<!-- open-source: end -->
- **OpenWrt**에서는 init 스크립트가 `/tmp/cloudme-test`를 만들고 소유자를 `cloudme-test` 사용자로 지정하므로 별도 작업이 필요하지 않습니다.
- **Android**의 업그레이드 디렉터리는 `/data/adb/cloudme-test/bin`이며 노드는 root로 실행됩니다.
  Android의 `/data`는 시스템 기본 설정에 따라 `system` 사용자(uid 1000)의 소유이며 소유 그룹에 쓰기 권한이 있습니다(0771).
  노드는 이 디렉터리에 한해 그룹 쓰기 권한을 허용합니다. 기타 사용자가 쓸 수 있는 디렉터리는 여전히 거부하며,
  `/data` 아래의 모든 디렉터리는 위와 같은 기준으로 검사합니다.

특정 버전에 문제가 있으면 해당 버전을 설치한 지 7일 미만인 노드만 롤백할 수 있습니다. 나머지 노드에는
문제를 수정한 새 버전을 배포하며, 해당 노드는 평소와 같이 새 버전을 설치합니다.
