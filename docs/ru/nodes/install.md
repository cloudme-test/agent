---
outline: 2
---
# Установка узла

[Получить токен установки](https://www.cloud.me/ru/account/contribute){.cmt-get-token}

Зарегистрируйтесь на сайте [www.cloud.me](https://www.cloud.me/ru/), подтвердите адрес электронной почты и откройте пункт «Предоставить узел» в разделе «Мой аккаунт».
Прочитайте и примите [правила для узлов](./rules), затем получите **одноразовый токен установки**. Токен действует 24 часа, и воспользоваться им можно только один раз.
Подставьте его вместо `YOUR_TOKEN` в командах ниже.

<!-- open-source: on -->
ПО узла имеет открытый исходный код: [github.com/cloudme-test/agent](https://github.com/cloudme-test/agent).
<!-- open-source: end -->

## Выберите способ для своего устройства {#choose}

| Ваше устройство | Как установить |
|---|---|
| Linux с systemd | [Одной командой](#linux) |
| Linux, если удобнее apt или dnf | [Пакет deb или rpm](#packages) |
| Устройство с Docker | [docker run](#docker) или [Docker Compose](#compose) |
| Устройство с Podman | [С root](#podman) или [без root](#podman-rootless) |
| Mac | [Одной командой](#macos) | <!-- macos: on -->
| Маршрутизатор с OpenWrt или ImmortalWrt | [Скрипт установки](#openwrt) |
| Маршрутизатор ASUS с Asuswrt-Merlin | [Скрипт установки](#merlin) |
| Телефон Android с root-доступом | [Модуль](#android) |

Скрипты установки удаляют токен из конфигурации после первого подключения узла. Если скрипт прекращает ожидание
до подключения узла, он сообщает, где еще хранится токен и как его удалить. Токен, который вы внесли сами (пакеты, контейнеры, страница LuCI),
автоматически не удаляется: для каждого способа ниже описан этот шаг.

### Если на устройстве есть учетные записи других людей {#token-file}

Пока работает скрипт установки, его командную строку, в том числе токен, видит каждый пользователь устройства. Если войти на устройство можете
только вы, это не имеет значения. В противном случае поместите токен в файл, который можете прочитать только вы: выполните эту команду, вставьте токен,
нажмите Enter, а затем Ctrl+D.

```sh
(umask 077; cat > cloudme-token)
```

В командах скриптов установки ниже пишите `--token-file cloudme-token` вместо `--token YOUR_TOKEN`, а после установки удалите файл.
Пример для Linux:

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --token-file cloudme-token
rm cloudme-token
```

## Linux (systemd) {#linux}

Нужны права root и systemd. Агент работает от имени отдельного пользователя `cloudme-test` с единственной привилегией `CAP_NET_RAW`
и [обновляется автоматически](./upgrades) с помощью подписанных пакетов.

### Установка {#linux-install}

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --token YOUR_TOKEN
```

### Проверка {#linux-check}

Когда узел подключится, скрипт сообщит об этом. Позже команда `cloudme-test-agent status` показывает `"connected": true`, если узел в сети,
а `sudo journalctl -u cloudme-test` выводит журнал.

### Удаление токена {#linux-token}

Это делает скрипт. Если он прекратил ожидание до подключения узла, выполните команду установки еще раз без `--token YOUR_TOKEN`,
когда узел будет в сети.

### Удаление узла {#linux-uninstall}

Удаляются все файлы, включая идентификационные данные узла.

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --uninstall
```

### Где находятся файлы {#linux-files}

Расположение файлов одинаково при установке скриптом и из пакетов.

- `/etc/cloudme-test/` — каталог настроек. Владелец — root, группа — `cloudme-test`, права доступа — 0750. Файлы `agent.conf` и `extra-ca.pem` (при использовании
  `--extra-ca`) принадлежат root. Агент может только читать эти файлы.
- `/var/lib/cloudme-test/` — каталог, куда агент записывает файл со своими идентификационными данными `identity.json` и счетчики трафика. В подкаталог `bin/`
  агент записывает новые версии программы и запускает их оттуда. Поэтому файловую систему, на которой находится `/var/lib`, нельзя монтировать
  с параметром `noexec`, иначе все обновления будут завершаться ошибкой.
- `/run/cloudme-test/status.json` — текущий статус.

## Пакеты deb / rpm {#packages}

Используйте либо пакеты, либо скрипт выше, но не оба способа сразу.

### Установка {#packages-install}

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

Затем добавьте токен и перезапустите службу (пакет уже запустил ее, а без токена она просто ждет):

```sh
echo 'CMT_TOKEN=YOUR_TOKEN' | sudo tee -a /etc/cloudme-test/agent.conf >/dev/null
sudo systemctl restart cloudme-test
```

### Проверка {#packages-check}

Команда `cloudme-test-agent status` показывает `"connected": true`, если узел в сети, а `sudo journalctl -u cloudme-test` выводит журнал.

### Удаление токена {#packages-token}

Когда узел появится на странице «Мои узлы» в разделе «Мой аккаунт», выполните:

```sh
sudo sed -i '/^CMT_TOKEN=/d' /etc/cloudme-test/agent.conf
```

### Удаление узла {#packages-uninstall}

Удаляются все файлы, включая идентификационные данные узла.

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

Образ: `ghcr.io/cloudme-test/agent` (amd64, arm64, armv7). Исходный код: [github.com/cloudme-test/agent](https://github.com/cloudme-test/agent).

### Установка {#docker-install}

```sh
docker run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=YOUR_TOKEN -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

`--network host` и `NET_RAW` нужны для PING и трассировки. В контейнере агент работает с uid 377 без прав root
и имеет только привилегию `NET_RAW`. Обновления хранятся в томе `/data`, поэтому для пересоздания контейнера новый образ не нужен.
Используйте именованный том (например, `cmt-data` из примера выше). При создании тома его владельцем автоматически становится пользователь с uid 377.
Если нужно смонтировать каталог хоста в `/data`, сначала выполните для него `sudo chown 377:377`. Не устанавливайте для каталога права доступа 0777.
На хосте с SELinux добавьте к параметру монтирования `:Z` (`-v /srv/cloudme-test:/data:Z`).

### Проверка {#docker-check}

```sh
docker exec cloudme-test-agent /usr/bin/cloudme-test-agent status
```

`"connected": true` означает, что узел в сети. Журнал: `docker logs cloudme-test-agent`.

### Удаление токена {#docker-token}

Токен остается в настройках контейнера (его можно увидеть с помощью `docker inspect`). Когда узел появится в разделе «Мой аккаунт»,
пересоздайте контейнер без токена; идентификационные данные узла хранятся в томе:

```sh
docker rm -f cloudme-test-agent
docker run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

### Удаление узла {#docker-uninstall}

В томе хранятся идентификационные данные узла.

```sh
docker rm -f cloudme-test-agent
docker volume rm cmt-data
```

Контейнеру, запущенному без `--name`, имя дал Docker: посмотрите его в выводе `docker ps` и подставьте вместо `cloudme-test-agent`.

## Docker Compose {#compose}

### Установка {#compose-install}

Сохраните следующее содержимое как `compose.yaml`:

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

Запустите узел в каталоге с этим файлом:

```sh
TOKEN=YOUR_TOKEN docker compose up -d
```

Compose называет том `<project>_cmt-data` (`<project>` — имя проекта Compose, по умолчанию имя каталога). Это не тот том
`cmt-data`, который создает `docker run`, поэтому при переходе от одного способа к другому узел получит новые
идентификационные данные.

### Проверка {#compose-check}

```sh
docker compose exec agent /usr/bin/cloudme-test-agent status
```

`"connected": true` означает, что узел в сети. Журнал: `docker compose logs agent`.

### Удаление токена {#compose-token}

Когда узел появится в разделе «Мой аккаунт», выполните ту же команду без `TOKEN=...`. Compose пересоздаст контейнер без токена, а
идентификационные данные останутся в томе:

```sh
docker compose up -d
```

### Удаление узла {#compose-uninstall}

В том же каталоге (будут удалены контейнер и том, в котором хранятся идентификационные данные узла):

```sh
docker compose down -v
```

## Podman (с root) {#podman}

Podman использует тот же образ. С root узел работает без ограничений; [без root](#podman-rootless) он не может выполнять трассировку и MTR.

### Установка {#podman-install}

Podman 4.4 и новее запускает узел как службу systemd из файла Quadlet. Сохраните токен в файле, который может читать только root:

```sh
sudo install -d -m 0755 /etc/cloudme-test
sudo install -m 0600 /dev/null /etc/cloudme-test/agent.env
echo 'TOKEN=YOUR_TOKEN' | sudo tee /etc/cloudme-test/agent.env >/dev/null
```

Сохраните следующее содержимое как `/etc/containers/systemd/cloudme-test-agent.container`:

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

Затем запустите службу:

```sh
sudo systemctl daemon-reload
sudo systemctl start cloudme-test-agent
```

Раздел `[Install]` запускает узел при каждой загрузке (`systemctl enable` не работает для службы, которую создает Quadlet). После
обновления агент завершает работу, и systemd снова запускает его уже в новой версии, которая хранится в томе `cmt-data`.

### Проверка {#podman-check}

```sh
sudo podman exec cloudme-test-agent /usr/bin/cloudme-test-agent status
```

`"connected": true` означает, что узел в сети. Журнал: `sudo journalctl -u cloudme-test-agent`.

### Удаление токена {#podman-token}

Когда узел появится в разделе «Мой аккаунт», удалите токен и перезапустите службу (идентификационные данные узла хранятся в томе):

```sh
sudo sed -i '/^TOKEN=/d' /etc/cloudme-test/agent.env
sudo systemctl restart cloudme-test-agent
```

### Удаление узла {#podman-uninstall}

В томе хранятся идентификационные данные узла.

```sh
sudo systemctl stop cloudme-test-agent
sudo rm /etc/containers/systemd/cloudme-test-agent.container /etc/cloudme-test/agent.env
sudo systemctl daemon-reload
sudo podman volume rm cmt-data
```

### Без systemd {#podman-single}

Без systemd то же самое делается одной командой с флагами Docker. После обновления контейнер перезапускается, но после перезагрузки
машины сам не запускается:

```sh
sudo podman run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=YOUR_TOKEN -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

Чтобы удалить такой узел, выполните:

```sh
sudo podman rm -f cloudme-test-agent
sudo podman volume rm cmt-data
```

## Podman без root (с ограничениями) {#podman-rootless}

Пользователь без root тоже может запустить узел, но с меньшими возможностями: **без трассировки и MTR** (Podman без root не дает raw-сокет),
а PING работает, только если ядро разрешает группе контейнера использовать ping-сокеты. Проверьте:

```sh
sysctl net.ipv4.ping_group_range
```

Два числа должны включать группу, от имени которой контейнер работает на хосте; `0 2147483647` включает все группы. Если выводится
`1 0` (ни одной группы), разрешите их:

```sh
echo 'net.ipv4.ping_group_range = 0 2147483647' | sudo tee /etc/sysctl.d/90-cloudme-test-ping.conf
sudo sysctl --system
```

### Установка {#podman-rootless-install}

От имени этого пользователя сохраните токен рядом с тем же файлом Quadlet в `~/.config/containers/systemd/`; отличается только файл с токеном:

```sh
mkdir -p ~/.config/containers/systemd
cd ~/.config/containers/systemd
install -m 0600 /dev/null cloudme-test-agent.env
echo 'TOKEN=YOUR_TOKEN' > cloudme-test-agent.env
```

Сохраните следующее содержимое как `~/.config/containers/systemd/cloudme-test-agent.container`:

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

`EnvironmentFile` без каталога указывает на файл, который лежит рядом с файлом службы. Запустите службу и сделайте так, чтобы она продолжала
работать после выхода из системы и после перезагрузки:

```sh
systemctl --user daemon-reload
systemctl --user start cloudme-test-agent
sudo loginctl enable-linger "$USER"
```

`sudo loginctl enable-linger` и, если этого требует проверка выше, настройка `net.ipv4.ping_group_range` — разовые шаги,
для которых нужны права администратора; `systemctl --user` нужно запускать в собственном сеансе входа этого пользователя,
а не после `su` или `sudo -u`, иначе не удастся подключиться к systemd этого пользователя.

Каталог хоста вместо именованного тома должен принадлежать uid 377 в пространстве имен этого пользователя: выполните от его имени
`podman unshare chown 377:377 <directory>` (обычный `chown 377:377` передаст каталог другому пользователю). На хосте с
SELinux добавьте `:Z` (`Volume=/srv/cloudme-test:/data:Z`).

### Проверка {#podman-rootless-check}

```sh
podman exec cloudme-test-agent /usr/bin/cloudme-test-agent status
```

`"connected": true` означает, что узел в сети. Журнал: `journalctl --user -u cloudme-test-agent`.

На странице «Мои узлы» будет указано, что узел не может выполнять трассировку и MTR; если запустить его [с root](#podman), эти возможности появятся.

### Удаление токена {#podman-rootless-token}

Когда узел появится в разделе «Мой аккаунт», удалите токен и перезапустите службу:

```sh
sed -i '/^TOKEN=/d' ~/.config/containers/systemd/cloudme-test-agent.env
systemctl --user restart cloudme-test-agent
```

### Удаление узла {#podman-rootless-uninstall}

Выполните от имени этого пользователя. В томе хранятся идентификационные данные узла.

```sh
systemctl --user stop cloudme-test-agent
rm ~/.config/containers/systemd/cloudme-test-agent.container ~/.config/containers/systemd/cloudme-test-agent.env
systemctl --user daemon-reload
podman volume rm cmt-data
```

<!-- open-source: end -->

<!-- macos: on -->
## macOS {#macos}

Для Mac, который всегда включен, например Mac mini, с macOS 13 или новее и процессором Apple или Intel. Что делает установщик, режим сна, VPN
и конфиденциальность — на странице [Узлы на macOS](./macos).

### Установка {#macos-install}

Откройте «Терминал», вставьте команду и по запросу введите пароль администратора этого Mac (при вводе символы не отображаются):

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --token YOUR_TOKEN
```

Права администратора нужны только установщику. Узел работает без них, от имени отдельной учетной записи, и [обновляется автоматически](./upgrades)
с помощью подписанных пакетов.

### Установка в обход VPN {#macos-real-line}

С этой командой узел использует собственную линию и публичный IP-адрес Mac, даже когда включено приложение VPN. Не используйте ее с VPN работодателя или
учебного заведения. Какие VPN удается обойти: [VPN и прокси](./macos#real-line).

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --token YOUR_TOKEN --real-line
```

На Mac, где узел уже работает, уберите из команды `--token YOUR_TOKEN`. При повторном запуске установщика этот выбор сохраняется. Чтобы отключить его,
выполните следующую команду: токен не нужен, узел и остальные настройки сохраняются.

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --no-real-line
```

### Проверка {#macos-check}

Когда узел подключится, скрипт сообщит об этом. Позже выполните:

```sh
/Library/cloudme-test/bin/cloudme-test-agent status
```

`"connected": true` означает, что узел в сети. Журнал: `/private/var/log/cloudme-test/agent.log`.

### Удаление токена {#macos-token}

Это делает скрипт. Если он прекратил ожидание до подключения узла, выполните команду установки еще раз без `--token YOUR_TOKEN`,
когда узел будет в сети.

### Удаление узла {#macos-uninstall}

Удаляются все файлы, включая идентификационные данные узла, а также служба и ее учетная запись. Выполняйте команду в «Терминале» на самом Mac. Поскольку
удаляется учетная запись, macOS спросит, можно ли «Терминалу» администрировать компьютер: нажмите «Разрешить».

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --uninstall
```
<!-- macos: end -->

## OpenWrt {#openwrt}

### Установка {#openwrt-install}

Только для OpenWrt 21.02: если маршрутизатор работает без перезагрузки больше 24 дней, перезагрузите его перед тем, как установить узел, самостоятельно обновить его пакет (через opkg или в LuCI) или изменить его настройки, иначе эта версия не сможет запустить узел. OpenWrt 22.03 и более новых версий это не касается.

Если установлен пакет узла версии v2.4.1 или новее, новые настройки, примененные в LuCI или командой `reload`, больше не останавливают работающий узел на таком маршрутизаторе; они вступают в силу после его перезагрузки. При автоматическом обновлении узла пакет не обновляется; [как его обновить](./upgrades#openwrt-package).

Подключитесь к маршрутизатору по SSH и выполните от имени root:

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --token YOUR_TOKEN
```

В зависимости от свободного места скрипт выбирает сборку, которая хранится во флеш-памяти, или сборку, которая скачивается в оперативную память при каждой загрузке системы.
Нужный режим можно задать явно параметром `--mode flash` или `--mode tmp`. Параметр `--luci` дополнительно устанавливает страницу настроек LuCI.
Агент работает от имени отдельного пользователя `cloudme-test` в изолированной среде ujail с единственной привилегией `CAP_NET_RAW`.
В варианте для оперативной памяти подпись выпуска программы проверяется каждый раз, когда программа скачивается при загрузке системы.

### Проверка {#openwrt-check}

```sh
cat /tmp/cloudme-test/status.json
```

`"connected": true` означает, что узел в сети. Журнал: `logread -e cloudme-test`. С параметром `--luci` то же самое показывает страница Services > Cloud.me Test.

### Удаление токена {#openwrt-token}

Это делает скрипт. Если он прекратил ожидание до подключения узла или вы ввели токен на странице LuCI (он сохраняется, пока вы не очистите поле), выполните:

```sh
uci delete cloudme-test.main.token
uci commit cloudme-test
/etc/init.d/cloudme-test reload
```

### Удаление узла {#openwrt-uninstall}

Удаляются пакеты, репозиторий с его ключами и все файлы.

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --uninstall
```

## Asuswrt-Merlin {#merlin}

### Установка {#merlin-install}

Выполните команду по SSH под учетной записью администратора маршрутизатора. Нужен процессор ARMv7 или ARM64 и включенный раздел JFFS (Administration > System >
Persistent JFFS2 partition).

```sh
curl -fsSL https://www.cloud.me/dl/merlin/install.sh | sh -s -- --token YOUR_TOKEN
```

В Asuswrt-Merlin агент работает от имени root, поскольку прошивка не предусматривает отдельных пользователей и разграничения привилегий для дополнений.
Сохраните владельца и права доступа `/jffs`, заданные прошивкой (root, 0755). Не ослабляйте эти ограничения.

### Проверка {#merlin-check}

```sh
/jffs/addons/cloudme-test/cloudme-test.sh status
```

`"connected": true` означает, что узел в сети. Журнал: `/tmp/cloudme-test/agent.log`.

### Удаление токена {#merlin-token}

Это делает скрипт. Если он прекратил ожидание до подключения узла, выполните команду установки еще раз без `--token YOUR_TOKEN`,
когда узел будет в сети.

### Удаление узла {#merlin-uninstall}

Удаляются все файлы и строка в `/jffs/scripts/services-start`, которая запускает узел при загрузке.

```sh
curl -fsSL https://www.cloud.me/dl/merlin/install.sh | sh -s -- --uninstall
```

## Телефоны на Android (с root-доступом) {#android}

Для измерений в мобильных сетях нужен телефон с Android 8.0 или новее и root-доступом (Magisk, KernelSU или APatch).

Настройки, расход батареи, трафик, DNS и известные проблемы описаны на странице [Узлы на Android](./android).

### Установка {#android-install}

1. Скачайте модуль [cloudme-test-android.zip](https://www.cloud.me/dl/android/cloudme-test-android.zip), установите его из памяти телефона
   в разделе «Модули» приложения Magisk (или KernelSU, APatch) и перезагрузите телефон. Модуль содержит программы для arm64 и armv7.
   Установщик оставляет только программу для процессора телефона и проверяет ее по контрольным суммам из пакета.
   Magisk не проверяет подпись модуля, поэтому после скачивания ZIP-архива сверьте его контрольную сумму SHA-256 (`sha256sum cloudme-test-android.zip`) с указанной в [SHA256SUMS](https://www.cloud.me/dl/android/SHA256SUMS).
2. Привяжите телефон одним из двух способов.
   - **Файл токена** — получите токен установки в разделе «Мой аккаунт» и нажмите «Скачать файл токена». Браузер сохранит
     `cloudme-test-token.txt` в папке «Загрузки» на телефоне. Модуль читает файл при загрузке телефона, периодически во время работы
     и по нажатию кнопки «Действие» у модуля в Magisk. В файле должен быть ровно один токен установки. Сразу после чтения модуль удаляет
     файл независимо от его содержимого. Приложения с разрешением «Доступ ко всем файлам» могут читать файлы в папке «Загрузки».
     Токен одноразовый и действует 24 часа. Если вас это беспокоит, воспользуйтесь командой ниже.
   - **Оболочка с правами root** — выполните команду ниже (`su` в Termux или `adb shell su` на компьютере).

     ```sh
     su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh bind YOUR_TOKEN'
     ```

### Проверка {#android-check}

Нажмите кнопку «Действие» у модуля в Magisk или выполните:

```sh
su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh status'
```

### Удаление токена {#android-token}

Это делает модуль: как только узел подключится или центральный сервер отклонит токен, токен удаляется из конфигурации.

### Удаление узла {#android-uninstall}

Удалите модуль в Magisk и перезагрузите телефон. Каталог `/data/adb/cloudme-test` будет удален вместе с идентификационными данными узла.

## После установки {#after-installing}

- Узел отображается на странице «Мои узлы» в разделе «Мой аккаунт». Новые узлы проходят **пробный период (1 час)** с автоматической проверкой результатов.
  Узлы, прошедшие проверку, получают реальные задачи в течение периода наблюдения. Заработанные за это время кредиты
  зачисляются по окончании наблюдения (см. [правила для узлов](./rules)).
- Вы можете задать суточный и месячный лимиты трафика и часы работы узла, а также в любой момент приостановить его работу или удалить его вместе со всеми файлами.
- Узел устанавливает только исходящие соединения и не прослушивает ни одного порта.
- Чтобы больше не предоставлять узел, сначала удалите его с устройства, затем удалите его на странице «Мои узлы» в разделе «Мой аккаунт».
  Удаленный узел исчезает из списка, не получает задач и не может подключиться снова; ожидающие кредиты проверяются как обычно. Чтобы снова запустить узел на этом устройстве, нужен новый токен.

## Автоматические обновления {#automatic-upgrades}

Узел сам устанавливает новые версии, предварительно проверив их подпись. Если на странице «Мои узлы» обновление отмечено как неудачное или вы хотите
смонтировать собственный каталог, см. страницу [Обновления и права на каталоги](./upgrades).
