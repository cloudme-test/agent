---
outline: 2
---
# Instalar um nó

[Obter um token de instalação](https://www.cloud.me/pt-br/account/contribute){.cmt-get-token}

Crie uma conta em [www.cloud.me](https://www.cloud.me/pt-br/), verifique seu e-mail e abra a opção "Contribuir com um nó" em Minha conta. Leia e
aceite as [regras dos nós](./rules) e obtenha um **token de instalação de uso único**. O token é válido por 24 horas e só pode ser usado uma vez.
Coloque-o no lugar de `YOUR_TOKEN` nos comandos abaixo.

<!-- open-source: on -->
O software do nó é de código aberto: [github.com/cloudme-test/agent](https://github.com/cloudme-test/agent).
<!-- open-source: end -->

## Escolha a forma de instalar no seu dispositivo {#choose}

| Seu dispositivo | Como instalar |
|---|---|
| Linux com systemd | [Um único comando](#linux) |
| Linux, se você prefere apt ou dnf | [Pacote deb ou rpm](#packages) |
| Máquina com Docker | [docker run](#docker) ou [Docker Compose](#compose) |
| Máquina com Podman | [Com root](#podman) ou [sem root](#podman-rootless) |
| Mac | [Um único comando](#macos) | <!-- macos: on -->
| Roteador com OpenWrt ou ImmortalWrt | [Script de instalação](#openwrt) |
| Roteador ASUS com Asuswrt-Merlin | [Script de instalação](#merlin) |
| Celular Android com acesso root | [Módulo](#android) |

Os scripts de instalação removem o token da configuração assim que o nó se conecta pela primeira vez. Se o script
parar de esperar antes disso, ele informa onde o token continua armazenado e como removê-lo. Um token que você mesmo inseriu (pacotes, contêineres,
página do LuCI) permanece até que você o remova: cada forma de instalação abaixo tem uma etapa para isso.

### Se outras pessoas têm conta no dispositivo {#token-file}

Enquanto um script de instalação é executado, todos os usuários do dispositivo podem ver a linha de comando dele, inclusive o token. Se só você
pode fazer login, isso não importa. Caso contrário, coloque o token em um arquivo que só você possa ler: execute este comando, cole o token,
pressione Enter e depois Ctrl+D.

```sh
(umask 077; cat > cloudme-token)
```

Nos comandos dos scripts de instalação abaixo, escreva `--token-file cloudme-token` no lugar de `--token YOUR_TOKEN` e exclua o arquivo
no final. No Linux:

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --token-file cloudme-token
rm cloudme-token
```

## Linux (systemd) {#linux}

Requer root e systemd. O agente é executado como o usuário dedicado `cloudme-test`, tem `CAP_NET_RAW` como único privilégio e
[se atualiza automaticamente](./upgrades) com pacotes assinados.

### Instalar {#linux-install}

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --token YOUR_TOKEN
```

### Verificar {#linux-check}

O script avisa quando o nó se conecta. Depois, `cloudme-test-agent status` mostra `"connected": true` quando o nó está online, e
`sudo journalctl -u cloudme-test` mostra o log.

### Remover o token {#linux-token}

O script faz isso. Se ele parou de esperar antes de o nó se conectar, execute o comando de instalação mais uma vez, sem `--token YOUR_TOKEN`,
quando o nó estiver online.

### Desinstalar {#linux-uninstall}

Todos os arquivos são excluídos, inclusive a identidade do nó.

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --uninstall
```

### Onde ficam os arquivos {#linux-files}

O script e os pacotes usam os mesmos locais para os arquivos.

- O diretório `/etc/cloudme-test/` contém as configurações. O proprietário é root, o grupo é `cloudme-test` e o modo é 0750. Os arquivos `agent.conf` e `extra-ca.pem` (quando se usa
  `--extra-ca`) pertencem a root. O agente tem apenas permissão de leitura nesses arquivos.
- O diretório `/var/lib/cloudme-test/` contém os arquivos que o próprio agente grava, incluindo seu arquivo de identidade `identity.json`, os contadores de tráfego e, em `bin/`,
  os executáveis das novas versões. Como o agente os executa dali, o sistema de arquivos de `/var/lib` deve ser montado
  sem `noexec`. Com essa opção, todas as atualizações falham.
- O arquivo `/run/cloudme-test/status.json` contém o status atual.

## Pacotes deb / rpm {#packages}

Use os pacotes ou o script acima, não os dois.

### Instalar {#packages-install}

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

Depois, adicione o token e reinicie o serviço (o pacote já o iniciou; sem um token, ele apenas espera):

```sh
echo 'CMT_TOKEN=YOUR_TOKEN' | sudo tee -a /etc/cloudme-test/agent.conf >/dev/null
sudo systemctl restart cloudme-test
```

### Verificar {#packages-check}

`cloudme-test-agent status` mostra `"connected": true` quando o nó está online, e `sudo journalctl -u cloudme-test` mostra o log.

### Remover o token {#packages-token}

Assim que o nó aparecer em "Meus nós", em Minha conta:

```sh
sudo sed -i '/^CMT_TOKEN=/d' /etc/cloudme-test/agent.conf
```

### Desinstalar {#packages-uninstall}

Todos os arquivos são excluídos, inclusive a identidade do nó.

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

Imagem: `ghcr.io/cloudme-test/agent` (amd64, arm64, armv7). Código-fonte: [github.com/cloudme-test/agent](https://github.com/cloudme-test/agent).

### Instalar {#docker-install}

```sh
docker run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=YOUR_TOKEN -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

`--network host` e `NET_RAW` são necessários para PING e traceroute. No contêiner, o agente é executado com o UID 377, sem usar a conta root,
e tem `NET_RAW` como único privilégio. As atualizações ficam no volume `/data`, o que permite recriar o contêiner com a mesma
imagem. Use um volume nomeado (como `cmt-data` acima). Um volume novo passa a pertencer automaticamente ao usuário de UID 377. Se precisar montar um
diretório do host em `/data`, execute `sudo chown 377:377` nesse diretório antes da montagem. Não use o modo 0777.
Em um host com SELinux, adicione `:Z` à montagem (`-v /srv/cloudme-test:/data:Z`).

### Verificar {#docker-check}

```sh
docker exec cloudme-test-agent /usr/bin/cloudme-test-agent status
```

`"connected": true` significa que o nó está online. O log: `docker logs cloudme-test-agent`.

### Remover o token {#docker-token}

O token permanece nas configurações do contêiner (você pode vê-lo com `docker inspect`). Assim que o nó aparecer em Minha conta, recrie o
contêiner sem o token; a identidade fica no volume:

```sh
docker rm -f cloudme-test-agent
docker run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

### Desinstalar {#docker-uninstall}

O volume contém a identidade do nó.

```sh
docker rm -f cloudme-test-agent
docker volume rm cmt-data
```

Um contêiner iniciado sem `--name` recebe um nome do Docker: veja-o com `docker ps` e use-o no lugar de `cloudme-test-agent`.

## Docker Compose {#compose}

### Instalar {#compose-install}

Salve este conteúdo como `compose.yaml`:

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

Inicie o nó no diretório do arquivo:

```sh
TOKEN=YOUR_TOKEN docker compose up -d
```

O Compose dá ao volume o nome `<project>_cmt-data` (`<project>` é o nome do projeto do Compose, por padrão o nome do
diretório). Esse não é o volume `cmt-data` do `docker run`, então alternar entre os dois começa com uma identidade de nó
nova.

### Verificar {#compose-check}

```sh
docker compose exec agent /usr/bin/cloudme-test-agent status
```

`"connected": true` significa que o nó está online. O log: `docker compose logs agent`.

### Remover o token {#compose-token}

Assim que o nó aparecer em Minha conta, execute o comando de novo, sem `TOKEN=...`. O Compose recria o contêiner sem o token, e a identidade
continua no volume:

```sh
docker compose up -d
```

### Desinstalar {#compose-uninstall}

No mesmo diretório (remove o contêiner e o volume, que contém a identidade do nó):

```sh
docker compose down -v
```

## Podman (com root) {#podman}

A mesma imagem funciona no Podman. Com root, o nó faz tudo; [sem root](#podman-rootless), ele não consegue executar traceroute nem MTR.

### Instalar {#podman-install}

O Podman 4.4 ou posterior executa o nó como um serviço do systemd a partir de um arquivo Quadlet. Guarde o token em um arquivo que só o root possa ler:

```sh
sudo install -d -m 0755 /etc/cloudme-test
sudo install -m 0600 /dev/null /etc/cloudme-test/agent.env
echo 'TOKEN=YOUR_TOKEN' | sudo tee /etc/cloudme-test/agent.env >/dev/null
```

Salve este conteúdo como `/etc/containers/systemd/cloudme-test-agent.container`:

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

Depois, inicie o serviço:

```sh
sudo systemctl daemon-reload
sudo systemctl start cloudme-test-agent
```

A seção `[Install]` inicia o nó a cada boot (`systemctl enable` não funciona em um serviço gerado pelo Quadlet). Depois de uma
atualização, o agente é encerrado e o systemd o inicia de novo já na versão nova, que fica no volume `cmt-data`.

### Verificar {#podman-check}

```sh
sudo podman exec cloudme-test-agent /usr/bin/cloudme-test-agent status
```

`"connected": true` significa que o nó está online. O log: `sudo journalctl -u cloudme-test-agent`.

### Remover o token {#podman-token}

Assim que o nó aparecer em Minha conta, remova o token e reinicie o serviço (a identidade fica no volume):

```sh
sudo sed -i '/^TOKEN=/d' /etc/cloudme-test/agent.env
sudo systemctl restart cloudme-test-agent
```

### Desinstalar {#podman-uninstall}

O volume contém a identidade do nó.

```sh
sudo systemctl stop cloudme-test-agent
sudo rm /etc/containers/systemd/cloudme-test-agent.container /etc/cloudme-test/agent.env
sudo systemctl daemon-reload
sudo podman volume rm cmt-data
```

### Sem o systemd {#podman-single}

Sem o systemd, basta um único comando, com as mesmas opções do Docker. O contêiner é reiniciado após uma atualização, mas não volta
sozinho depois que a máquina é reiniciada:

```sh
sudo podman run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=YOUR_TOKEN -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

Para desinstalar:

```sh
sudo podman rm -f cloudme-test-agent
sudo podman volume rm cmt-data
```

## Podman sem root (limitado) {#podman-rootless}

Um usuário sem root também pode executar o nó, mas com menos recursos: **sem traceroute e sem MTR** (o Podman sem root não fornece socket bruto),
e o PING só funciona quando o kernel permite que o grupo do contêiner use sockets de ping. Verifique:

```sh
sysctl net.ipv4.ping_group_range
```

Os dois números devem incluir o grupo com o qual o contêiner é executado no host; `0 2147483647` inclui todos os grupos. Se o comando exibir
`1 0` (nenhum grupo), libere-os:

```sh
echo 'net.ipv4.ping_group_range = 0 2147483647' | sudo tee /etc/sysctl.d/90-cloudme-test-ping.conf
sudo sysctl --system
```

### Instalar {#podman-rootless-install}

Como esse usuário, coloque o token ao lado da mesma unidade Quadlet em `~/.config/containers/systemd/`; só o arquivo do token é diferente:

```sh
mkdir -p ~/.config/containers/systemd
cd ~/.config/containers/systemd
install -m 0600 /dev/null cloudme-test-agent.env
echo 'TOKEN=YOUR_TOKEN' > cloudme-test-agent.env
```

Salve este conteúdo como `~/.config/containers/systemd/cloudme-test-agent.container`:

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

Um `EnvironmentFile` sem diretório é o arquivo que está ao lado da unidade. Inicie o serviço e mantenha-o em execução depois que você
encerrar a sessão e após uma reinicialização:

```sh
systemctl --user daemon-reload
systemctl --user start cloudme-test-agent
sudo loginctl enable-linger "$USER"
```

`sudo loginctl enable-linger` e, se a verificação acima pedir, o ajuste `net.ipv4.ping_group_range` são etapas únicas que
exigem um administrador; `systemctl --user` deve ser executado na própria sessão de login desse usuário, não depois de
`su` nem de `sudo -u`, pois assim não alcança o systemd desse usuário.

Um diretório do host no lugar do volume nomeado deve pertencer ao UID 377 dentro do namespace desse usuário: execute
`podman unshare chown 377:377 <directory>` como esse usuário (um `chown 377:377` simples atribui o diretório a outro usuário). Em um host com
SELinux, adicione `:Z` (`Volume=/srv/cloudme-test:/data:Z`).

### Verificar {#podman-rootless-check}

```sh
podman exec cloudme-test-agent /usr/bin/cloudme-test-agent status
```

`"connected": true` significa que o nó está online. O log: `journalctl --user -u cloudme-test-agent`.

"Meus nós" informa que o nó não pode executar traceroute nem MTR; executá-lo [com root](#podman) acrescenta esses recursos.

### Remover o token {#podman-rootless-token}

Assim que o nó aparecer em Minha conta, remova o token e reinicie o serviço:

```sh
sed -i '/^TOKEN=/d' ~/.config/containers/systemd/cloudme-test-agent.env
systemctl --user restart cloudme-test-agent
```

### Desinstalar {#podman-rootless-uninstall}

Execute como esse usuário. O volume contém a identidade do nó.

```sh
systemctl --user stop cloudme-test-agent
rm ~/.config/containers/systemd/cloudme-test-agent.container ~/.config/containers/systemd/cloudme-test-agent.env
systemctl --user daemon-reload
podman volume rm cmt-data
```

<!-- open-source: end -->

<!-- macos: on -->
## macOS {#macos}

Para um Mac que fica sempre ligado, como um Mac mini, com macOS 13 ou posterior e chip da Apple ou processador Intel. O que o instalador faz, repouso, VPN e
privacidade: [Nós macOS](./macos).

### Instalar {#macos-install}

Abra o Terminal, cole o comando e, quando for solicitado, digite a senha de um administrador deste Mac (nada aparece enquanto você digita):

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --token YOUR_TOKEN
```

Só o instalador precisa de permissões de administrador. O nó é executado sem elas, com uma conta própria, e [se atualiza automaticamente](./upgrades) com
pacotes assinados.

### Sem passar pela VPN {#macos-real-line}

Com este comando, o nó usa a conexão e o endereço IP público do próprio Mac, mesmo com um app de VPN ligado. Não use com a VPN da sua empresa ou escola.
Quais VPNs ele consegue evitar: [VPN e apps de proxy](./macos#real-line).

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --token YOUR_TOKEN --real-line
```

Em um Mac que já hospeda um nó, omita `--token YOUR_TOKEN`. A opção continua valendo quando você executa o instalador de novo. Para desativá-la, execute o
comando a seguir: não é preciso um token, e o nó e as outras configurações são mantidos.

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --no-real-line
```

### Verificar {#macos-check}

O script avisa quando o nó se conecta. Depois, execute:

```sh
/Library/cloudme-test/bin/cloudme-test-agent status
```

`"connected": true` significa que o nó está online. O log: `/private/var/log/cloudme-test/agent.log`.

### Remover o token {#macos-token}

O script faz isso. Se ele parou de esperar antes de o nó se conectar, execute o comando de instalação mais uma vez, sem `--token YOUR_TOKEN`,
quando o nó estiver online.

### Desinstalar {#macos-uninstall}

Todos os arquivos são excluídos, inclusive a identidade do nó, além do serviço e da conta dele. Execute no Terminal, no próprio Mac. Como uma conta é
excluída, o macOS pergunta se o Terminal pode administrar o computador: clique em "Permitir".

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --uninstall
```
<!-- macos: end -->

## OpenWrt {#openwrt}

### Instalar {#openwrt-install}

Somente no OpenWrt 21.02: se o roteador estiver há mais de 24 dias sem reiniciar, reinicie-o antes de instalar o nó, de atualizar o pacote dele por conta própria (com opkg ou no LuCI) ou de alterar as configurações dele; caso contrário, essa versão não consegue iniciá-lo. O OpenWrt 22.03 e as versões posteriores não são afetados.

Com a versão v2.4.1 ou posterior do pacote do nó, aplicar novas configurações no LuCI ou com `reload` não interrompe mais um nó em execução em um roteador assim; elas passam a valer depois que o roteador for reiniciado. As atualizações automáticas do nó não atualizam o pacote; [veja como fazer isso](./upgrades#openwrt-package).

Execute no roteador por SSH, como root:

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --token YOUR_TOKEN
```

Conforme o espaço livre, o script escolhe entre a versão que fica na memória flash e a versão baixada para a memória RAM a cada inicialização
(você pode forçar um dos modos com `--mode flash` ou `--mode tmp`). A opção `--luci` também instala a página de configurações do LuCI. O agente é executado como o usuário dedicado
`cloudme-test` em um ambiente ujail, com `CAP_NET_RAW` como único privilégio. No modo em RAM, a assinatura da versão publicada do programa é verificada
sempre que ele é baixado durante a inicialização.

### Verificar {#openwrt-check}

```sh
cat /tmp/cloudme-test/status.json
```

`"connected": true` significa que o nó está online. O log: `logread -e cloudme-test`. Com `--luci`, a página Services > Cloud.me Test mostra o mesmo.

### Remover o token {#openwrt-token}

O script faz isso. Se ele parou de esperar antes de o nó se conectar, ou se você inseriu o token na página do LuCI (ele fica até você limpar o campo):

```sh
uci delete cloudme-test.main.token
uci commit cloudme-test
/etc/init.d/cloudme-test reload
```

### Desinstalar {#openwrt-uninstall}

Os pacotes, o repositório com suas chaves e todos os arquivos são removidos.

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --uninstall
```

## Asuswrt-Merlin {#merlin}

### Instalar {#merlin-install}

Execute por SSH com a conta de administrador do roteador. O roteador precisa ter CPU ARMv7 ou ARM64 e o JFFS ativado (Administration > System >
Persistent JFFS2 partition).

```sh
curl -fsSL https://www.cloud.me/dl/merlin/install.sh | sh -s -- --token YOUR_TOKEN
```

No Asuswrt-Merlin, o agente é executado como root porque o firmware não oferece usuários dedicados nem separação de privilégios para complementos. Mantenha
`/jffs` com o proprietário e o modo definidos pelo firmware (root, 0755), sem ampliar o acesso ao diretório.

### Verificar {#merlin-check}

```sh
/jffs/addons/cloudme-test/cloudme-test.sh status
```

`"connected": true` significa que o nó está online. O log: `/tmp/cloudme-test/agent.log`.

### Remover o token {#merlin-token}

O script faz isso. Se ele parou de esperar antes de o nó se conectar, execute o comando de instalação mais uma vez, sem `--token YOUR_TOKEN`,
quando o nó estiver online.

### Desinstalar {#merlin-uninstall}

Todos os arquivos são removidos, assim como a linha de `/jffs/scripts/services-start` que inicia o nó a cada boot.

```sh
curl -fsSL https://www.cloud.me/dl/merlin/install.sh | sh -s -- --uninstall
```

## Celulares Android (com acesso root) {#android}

Para medir redes de dados móveis, você precisa de um celular com acesso root (Magisk, KernelSU ou APatch) e Android 8.0 ou posterior.

Configurações, bateria, tráfego, DNS e problemas conhecidos: [Nós Android](./android).

### Instalar {#android-install}

1. Baixe o módulo [cloudme-test-android.zip](https://www.cloud.me/dl/android/cloudme-test-android.zip), instale-o a partir do armazenamento em
   "Módulos" no Magisk (ou no KernelSU ou APatch) e reinicie o celular. O módulo inclui os programas para arm64 e armv7. O instalador mantém
   apenas o programa correspondente à CPU do celular e confere sua integridade com as somas de verificação do pacote.
   Como o Magisk não verifica a assinatura do módulo, após baixar o arquivo ZIP, compare sua soma de verificação SHA-256 (`sha256sum cloudme-test-android.zip`) com a indicada em [SHA256SUMS](https://www.cloud.me/dl/android/SHA256SUMS).
2. Você pode vincular o celular de duas formas.
   - **Arquivo do token** — Obtenha um token de instalação em Minha conta e toque em "Baixar arquivo do token". O navegador salva
     `cloudme-test-token.txt` na pasta "Downloads" do celular. O módulo lê o arquivo na inicialização, de tempos em tempos e quando você
     toca no botão "Ação" do módulo no Magisk. O arquivo precisa conter exatamente um token de instalação. O módulo o apaga assim que
     termina de lê-lo, independentemente do conteúdo. Aplicativos com a permissão "Acesso a todos os arquivos" podem ler os arquivos
     da pasta "Downloads". O token é válido por 24 horas e só pode ser usado uma vez. Se isso preocupar você, use o comando abaixo.
   - **Shell com acesso root** — Execute o comando abaixo (`su` no Termux ou `adb shell su` em um computador).

     ```sh
     su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh bind YOUR_TOKEN'
     ```

### Verificar {#android-check}

Toque no botão "Ação" do módulo no Magisk ou execute:

```sh
su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh status'
```

### Remover o token {#android-token}

O módulo faz isso: assim que o nó se conecta ou o servidor central rejeita o token, o token é removido da configuração.

### Desinstalar {#android-uninstall}

Remova o módulo no Magisk e reinicie o celular. O diretório `/data/adb/cloudme-test` é excluído junto com a identidade do nó.

## Após a instalação {#after-installing}

- O nó aparece em "Meus nós" em Minha conta. Cada nó novo passa por uma **fase experimental de 1 hora**, com análise automática. Se for aprovado,
  o nó executa tarefas reais durante um período de observação. Os créditos que ele ganhar nesse período são pagos ao fim do
  período de observação (consulte as [regras dos nós](./rules)).
- Você pode definir limites diários e mensais de tráfego e horários de funcionamento, pausar o nó a qualquer momento ou desinstalá-lo (o que remove todos os arquivos).
- O nó só estabelece conexões de saída e não escuta em nenhuma porta.
- Para deixar de contribuir com um nó, primeiro desinstale-o do dispositivo e depois remova-o em "Meus nós", em Minha conta. O nó removido sai da lista, não recebe
  mais tarefas e não pode se conectar de novo; os créditos pendentes são verificados como sempre. Para voltar a executar um nó nesse dispositivo, use um token novo.

## Atualizações automáticas {#automatic-upgrades}

O nó instala as novas versões automaticamente, depois de verificar a assinatura. Se "Meus nós" mostrar que uma atualização falhou, ou se você quiser montar um
diretório próprio, consulte [Atualizações e permissões de diretórios](./upgrades).
