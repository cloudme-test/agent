# Instalar um nó

Crie uma conta em [www.cloud.me](https://www.cloud.me/), confirme seu endereço de e-mail e abra a opção "Contribuir com um nó" na área de membros. Leia e
aceite as [regras dos nós](./rules) e obtenha um **token de instalação de uso único**. O token é válido por 24 horas e só pode ser usado uma vez. Os
scripts de instalação (Linux, OpenWrt, Merlin) removem o token da configuração assim que o nó se conecta pela primeira vez. Se o script
parar de esperar antes disso, ele informa onde o token continua armazenado e como removê-lo. Se você inserir o token na
configuração por conta própria (nos pacotes deb / rpm ou na página do LuCI), ele não será removido automaticamente. Cada seção abaixo indica onde ele
fica e como removê-lo.

## Linux (systemd) {#linux-systemd}

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --token YOUR_TOKEN
```

A instalação requer root e systemd. O agente é executado como o usuário dedicado `cloudme-test`, tem `CAP_NET_RAW` como único privilégio e se atualiza
automaticamente com pacotes assinados. Para desinstalar, execute o comando abaixo.

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --uninstall
```

O script e os pacotes usam os mesmos locais para os arquivos.

- O diretório `/etc/cloudme-test/` contém as configurações. O proprietário é root, o grupo é `cloudme-test` e o modo é 0750. Os arquivos `agent.conf` e `extra-ca.pem` (quando se usa
  `--extra-ca`) pertencem a root. O agente tem apenas permissão de leitura nesses arquivos.
- O diretório `/var/lib/cloudme-test/` contém os arquivos que o próprio agente grava, incluindo seu arquivo de identidade `identity.json`, os contadores de tráfego e, em `bin/`,
  os executáveis das novas versões. Como o agente os executa dali, o sistema de arquivos de `/var/lib` deve ser montado
  sem `noexec`. Com essa opção, todas as atualizações falham.
- O arquivo `/run/cloudme-test/status.json` contém o status atual.

### Repositórios de pacotes (deb / rpm) {#package-repositories-deb-rpm}

Você também pode instalar o agente pelos pacotes. Escolha apenas um dos dois métodos de instalação, o script de uma linha acima ou os pacotes.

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

Depois, adicione uma linha com o token ao arquivo `/etc/cloudme-test/agent.conf` no formato `CMT_TOKEN=YOUR_TOKEN` e execute
`sudo systemctl restart cloudme-test` (o pacote habilita e inicia o serviço, que fica à espera do token enquanto nenhum estiver configurado). A linha
permanece no arquivo até que você a remova. Assim que o nó aparecer em "Meus nós" na área de membros, exclua a linha com
`sudo sed -i '/^CMT_TOKEN=/d' /etc/cloudme-test/agent.conf`.

O agente instalado por pacote também se atualiza automaticamente, com verificação de assinatura. As novas versões são baixadas para `/var/lib/cloudme-test/bin`
e executadas de lá, sem passar pelo apt / dnf. Por isso, aqui também é preciso montar `/var/lib` sem `noexec`. Uma atualização do pacote via apt / dnf
substitui `/usr/bin/cloudme-test-agent`. O agente inicia a mais recente das duas versões.

<!-- open-source: on -->
## Docker {#docker}

```sh
docker run -d --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=YOUR_TOKEN -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

`--network host` e `NET_RAW` são necessários para PING e traceroute. No contêiner, o agente é executado com o UID 377, sem usar a conta root,
e tem `NET_RAW` como único privilégio. As atualizações ficam no volume `/data`, o que permite recriar o contêiner com a mesma
imagem. Use um volume nomeado (como `cmt-data` acima). Um volume novo passa a pertencer automaticamente ao usuário de UID 377. Se precisar montar um
diretório do host em `/data`, execute `sudo chown 377:377` nesse diretório antes da montagem. Não use o modo 0777.
Em um host com SELinux, adicione `:Z` à montagem (`-v /srv/cloudme-test:/data:Z`).

O token permanece nas configurações do contêiner (você pode vê-lo com `docker inspect`). Assim que o nó aparecer na área de membros,
recrie o contêiner sem `-e TOKEN` (a identidade fica no volume). Execute `docker rm -f <container>` e depois o comando
acima sem `-e TOKEN=...`.

### Docker Compose {#docker-compose}

As mesmas configurações em um arquivo `compose.yaml`:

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

Inicie o nó no diretório do arquivo com `TOKEN=YOUR_TOKEN docker compose up -d`. Assim que o nó aparecer na área de
membros, execute `docker compose up -d` de novo, sem `TOKEN=...`: o Compose recria o contêiner sem o token, e a
identidade continua no volume.

O Compose dá ao volume o nome `<project>_cmt-data` (`<project>` é o nome do projeto do Compose, por padrão o nome do
diretório). Esse não é o volume `cmt-data` do `docker run`, então alternar entre os dois começa com uma identidade de nó
nova. Para desinstalar, execute `docker compose down -v` no mesmo diretório (remove o contêiner e o volume, que contém a
identidade do nó).

## Podman {#podman}

A mesma imagem funciona no Podman. Com root, o nó faz tudo; sem root, ele não consegue executar traceroute nem MTR.

### Com root (recomendado) {#podman-rootful}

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
atualização, o agente é encerrado e o systemd o inicia de novo já na versão nova, que fica no volume `cmt-data`. Assim que o nó
aparecer na área de membros, remova o token e reinicie o serviço (a identidade fica no volume):

```sh
sudo sed -i '/^TOKEN=/d' /etc/cloudme-test/agent.env
sudo systemctl restart cloudme-test-agent
```

Sem o systemd, basta um único comando, com as mesmas opções do Docker. O contêiner é reiniciado após uma atualização, mas não volta
sozinho depois que a máquina é reiniciada:

```sh
sudo podman run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=YOUR_TOKEN -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

Para desinstalar, execute `sudo systemctl stop cloudme-test-agent`, apague os dois arquivos (`/etc/containers/systemd/cloudme-test-agent.container`
e `/etc/cloudme-test/agent.env`), execute `sudo systemctl daemon-reload` e, por fim, `sudo podman volume rm cmt-data` (o volume contém
a identidade do nó).

### Sem root (limitado) {#podman-rootless}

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

Assim que o nó aparecer na área de membros, remova o token (`sed -i '/^TOKEN=/d' ~/.config/containers/systemd/cloudme-test-agent.env`)
e execute `systemctl --user restart cloudme-test-agent`. "Meus nós" informa que o nó não pode executar traceroute nem MTR; executá-lo
com root, como acima, acrescenta esses recursos.

Um diretório do host no lugar do volume nomeado deve pertencer ao UID 377 dentro do namespace desse usuário: execute
`podman unshare chown 377:377 <directory>` como esse usuário (um `chown 377:377` simples atribui o diretório a outro usuário). Em um host com
SELinux, adicione `:Z` (`Volume=/srv/cloudme-test:/data:Z`).

Para desinstalar, como esse usuário execute `systemctl --user stop cloudme-test-agent`, apague os dois arquivos
(`~/.config/containers/systemd/cloudme-test-agent.container` e `~/.config/containers/systemd/cloudme-test-agent.env`),
execute `systemctl --user daemon-reload` e, por fim, `podman volume rm cmt-data` (o volume contém a identidade do nó).

<!-- open-source: end -->

## OpenWrt {#openwrt}

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --token YOUR_TOKEN
```

Conforme o espaço livre, o script escolhe entre a versão que fica na memória flash e a versão baixada para a memória RAM a cada inicialização
(você pode forçar um dos modos com `--mode flash` ou `--mode tmp`). A opção `--luci` também instala a página de configurações do LuCI. O agente é executado como o usuário dedicado
`cloudme-test` em um ambiente ujail, com `CAP_NET_RAW` como único privilégio. No modo em RAM, a assinatura da versão publicada do programa é verificada
sempre que ele é baixado durante a inicialização.

O token é armazenado em `/etc/config/cloudme-test` (modo 0600, com permissão de leitura apenas para root). Um token inserido na página do LuCI fica na configuração
até que você limpe o campo ou execute `uci delete cloudme-test.main.token; uci commit cloudme-test`.

## Asuswrt-Merlin {#asuswrt-merlin}

```sh
curl -fsSL https://www.cloud.me/dl/merlin/install.sh | sh -s -- --token YOUR_TOKEN
```

No Asuswrt-Merlin, o agente é executado como root porque o firmware não oferece usuários dedicados nem separação de privilégios para complementos. Mantenha
`/jffs` com o proprietário e o modo definidos pelo firmware (root, 0755), sem ampliar o acesso ao diretório.

## Celulares Android (com acesso root)

Para medir redes de dados móveis, você precisa de um celular com acesso root (Magisk, KernelSU ou APatch) e Android 8.0 ou posterior.

O nó Android está no canal estável desde a versão v2.0.0. Antes disso, ele ficava no canal beta, e o módulo gravava `CMT_CHANNEL=beta` no arquivo `agent.conf`, com `# CMT_CHANNEL_SET_BY=installer` na linha logo acima. O módulo v2.0.0 e os posteriores removem essas duas linhas. Se você instalou um módulo anterior, baixe o módulo de novo e instale-o por cima do antigo. O celular continua sendo o mesmo nó. O módulo preserva o canal que você tiver configurado manualmente no `agent.conf`.

1. Baixe o módulo [cloudme-test-android.zip](https://www.cloud.me/dl/android/cloudme-test-android.zip), instale-o a partir do armazenamento em
   "Módulos" no Magisk (ou no KernelSU ou APatch) e reinicie o celular. O módulo inclui os programas para arm64 e armv7. O instalador mantém
   apenas o programa correspondente à CPU do celular e confere sua integridade com as somas de verificação do pacote.
   Como o Magisk não verifica a assinatura do módulo, após baixar o arquivo ZIP, compare sua soma de verificação SHA-256 (`sha256sum cloudme-test-android.zip`) com a indicada em [SHA256SUMS](https://www.cloud.me/dl/android/SHA256SUMS).
2. Você pode vincular o celular de duas formas.
   - **Arquivo do token** — Obtenha um token de instalação na área de membros e toque em "Baixar arquivo do token". O navegador salva
     `cloudme-test-token.txt` na pasta "Downloads" do celular. O módulo lê o arquivo na inicialização, de tempos em tempos e quando você
     toca no botão "Ação" do módulo no Magisk. O arquivo precisa conter exatamente um token de instalação. O módulo o apaga assim que
     termina de lê-lo, independentemente do conteúdo. Aplicativos com a permissão "Acesso a todos os arquivos" podem ler os arquivos
     da pasta "Downloads". O token é válido por 24 horas e só pode ser usado uma vez. Se isso preocupar você, use o comando abaixo.
   - **Shell com acesso root** — Execute o comando abaixo (`su` no Termux ou `adb shell su` em um computador).

     ```sh
     su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh bind YOUR_TOKEN'
     ```

   Assim que o nó se conecta ou o servidor central rejeita o token, o token é removido da configuração.

O nó é executado como root e mantém todos os arquivos em `/data/adb/cloudme-test`, com acesso apenas para root. Assim, a identidade do nó
é preservada quando o módulo é atualizado.

- `module.conf` contém as configurações do módulo. Com `ONLY_CELLULAR=1` (padrão), o nó funciona apenas com dados móveis, para quando
  o celular se conecta ao Wi-Fi e volta a funcionar com dados móveis. Mantenha esse valor se já houver outro nó funcionando em casa
  (um roteador, um computador ou outro celular). Com `ONLY_CELLULAR=0`, o celular compartilharia o endereço IPv4 desse nó no Wi-Fi de
  casa, e dois nós no mesmo endereço IPv4 são encaminhados para análise manual. `WAKELOCK=charging` (padrão) mantém o celular ativo
  durante o carregamento. `always` mantém o celular ativo o tempo todo (consome mais bateria). Com `off`, o celular pode entrar em
  suspensão e o nó fica offline quando a tela se apaga. Depois de mudar a configuração, execute
  `su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh restart'`.
- `agent.conf` e `identity.json` contêm as configurações e a identidade do nó. `run/` contém o status e os logs (`agent.log`,
  `supervisor.log`). `bin/` contém os programas baixados pelas atualizações automáticas.

Na bateria e com a tela apagada, o celular entra em suspensão normalmente. A partir da versão v2.0.0, o nó o desperta por um
instante a cada 25 segundos, aproximadamente, para manter a conexão, e também para executar os testes. Assim, ele permanece online.
As versões anteriores ficavam offline na maior parte desse tempo. Isso consome um pouco de bateria. Com `WAKELOCK=off`, o nó não
desperta o celular e fica offline sempre que ele entra em suspensão. Com `WAKELOCK=always`, o celular nunca entra em suspensão,
o que aumenta de forma perceptível o consumo de bateria.

Para verificar o status, toque no botão "Ação" do módulo no Magisk ou execute
`su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh status'`.
A linha `network:` termina com `private_dns=`, que indica se o celular está
usando DNS particular nessa rede no momento (`off`, `opportunistic`,
`hostname`), mesmo quando esse estado difere da opção selecionada. Com a
opção "Automático", o valor exibido é `off` enquanto os servidores DNS da
rede não oferecerem suporte a DNS sobre TLS.

Uma atualização do módulo preserva `/data/adb/cloudme-test/module.conf`,
incluindo suas alterações, pois o arquivo só é copiado para esse local na
primeira instalação do módulo. As configurações e observações da nova versão
estão na cópia do arquivo que fica no diretório do módulo,
`/data/adb/modules/cloudme-test/module.conf`.

Por padrão, um nó Android usa até **2 GB** de tráfego por mês. Você pode alterar o limite em "Meus nós" na área de membros, até o
máximo de 30 GB. Por padrão, não há limite diário.

O nó resolve nomes usando os servidores DNS da rede atual (da operadora) e não usa o "DNS particular" do celular. Isso vale para
qualquer modo. Mesmo no modo "Nome do host do provedor de DNS particular", as consultas DNS do próprio nó e os testes de DNS com a
opção "Resolvedor do nó" usam os servidores DNS da rede, sem consultar o servidor DNS particular. O nó usa apenas os servidores DNS
para os quais a rede tem rota (em uma rede móvel que só oferece IPv4, ele resolve nomes mesmo que a operadora liste primeiro os
servidores IPv6). Se um servidor estiver inacessível, o nó consulta o próximo e, nas próprias consultas, faz o mesmo se um servidor
não responder. Se a rede não informar nenhum servidor DNS ou se nenhum deles responder, o nó usa resolvedores públicos
(223.5.5.5, 1.1.1.1) apenas nas próprias conexões com o servidor central. As medições não usam esses resolvedores como alternativa.

Para desinstalar, remova o módulo no Magisk e reinicie o celular. O diretório `/data/adb/cloudme-test` é excluído junto com a identidade do nó.
Depois, exclua o nó na área de membros.

### Problemas conhecidos (Android) {#known-issues-android}

- Se todos os servidores DNS da operadora falharem, as consultas DNS do próprio nó passam a usar resolvedores públicos por 2 minutos.
  Se a rede bloquear esses resolvedores, a reconexão pode levar até 2 minutos a mais. Com o celular em suspensão, pode demorar ainda mais.

## Após a instalação {#after-installing}

- O nó aparece em "Meus nós" na área de membros. Cada nó novo passa por um **período de teste de 1 hora**, com avaliação automática. Se for aprovado,
  o nó executa tarefas reais durante um período de monitoramento de 72 horas. Os créditos que ele ganhar nesse período são pagos ao fim do
  monitoramento (consulte as [regras dos nós](./rules)).
- Você pode definir limites diários e mensais de tráfego e horários de funcionamento, pausar o nó a qualquer momento ou desinstalá-lo (o que remove todos os arquivos).
- O nó só estabelece conexões de saída e não escuta em nenhuma porta.

## Atualizações automáticas {#automatic-upgrades}

O nó baixa as novas versões, verifica suas assinaturas e as instala automaticamente. Para iniciar um programa atualizado, o nó exige que
todos os diretórios, desde a raiz até o diretório de atualização, pertençam a root ou ao usuário do próprio nó e que
o grupo e os demais usuários não tenham permissão de escrita nesses diretórios (um diretório acima do diretório de atualização
é aceito como exceção se pertencer a root e tiver o sticky bit ativado, como `/tmp`). Se algum diretório não atender a esses requisitos, o nó mantém a versão atual
em execução, sem instalar nem iniciar a nova versão. Nesse caso, "Meus nós" na área de membros indica que a atualização falhou,
`cloudme-test-agent status` exibe `unsafe_bin_dir` (versões mais antigas exibem `download_failed`) e o log identifica o diretório inseguro.

- No **Asuswrt-Merlin**, o diretório de atualização é `/jffs/addons/cloudme-test/bin` e o nó é executado como root. Na configuração padrão do
  firmware, `/jffs` e `/jffs/addons` pertencem a root e têm modo 0755, o que atende aos requisitos. Não atribua o modo 0777 ou 0775 a `/jffs`,
  `/jffs/addons` ou `/jffs/addons/cloudme-test`, nem transfira a propriedade desses diretórios para outro usuário.
<!-- open-source: on -->
- No **Docker**, use um volume nomeado, como `-v cmt-data:/data`. O contêiner só vê o ponto de montagem, sem acesso aos diretórios do
  host acima dele. Os caminhos verificados são `/`, `/data` e `/data/bin` no contêiner. Assim, se você fizer uma montagem bind de um
  diretório do host em `/data`, esse diretório deve pertencer a root ou ao usuário com o qual o nó é executado no contêiner e
  não pode permitir escrita pelo grupo nem por outros usuários (os modos 0777 e 0775 são rejeitados). A exceção é um diretório com sticky bit ativado que pertença
  a root (como `/tmp` com modo 1777).
- No **Podman**, vale o mesmo que no Docker. Com o Podman sem root, "o usuário com o qual o nó é executado no contêiner" em um diretório do host é
  o UID 377 dentro do namespace do seu usuário: atribua o diretório a ele com `podman unshare chown 377:377 <directory>`.
<!-- open-source: end -->
- No **OpenWrt**, o script de inicialização cria `/tmp/cloudme-test` e define o usuário `cloudme-test` como proprietário do diretório. Você não precisa fazer nada.
- No **Android**, o diretório de atualização é `/data/adb/cloudme-test/bin` e o nó é executado como root. Por padrão no Android,
  `/data` pertence ao usuário `system` (uid 1000) e o grupo tem permissão de escrita (0771). O nó aceita essa permissão para o grupo
  apenas nesse diretório. Diretórios em que outros usuários podem escrever continuam sendo rejeitados. Todos os diretórios abaixo de
  `/data` são verificados conforme descrito acima.

Se uma versão apresentar um problema, só podemos reverter a atualização nos nós que instalaram essa versão há menos de 7 dias. Para os demais,
publicamos uma nova versão corrigida, que os nós instalam normalmente.
