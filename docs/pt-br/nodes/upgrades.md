# Atualizações e permissões de diretórios

O nó baixa as novas versões, verifica suas assinaturas e as instala automaticamente. Para iniciar um programa atualizado, o nó exige que
todos os diretórios, desde a raiz até o diretório de atualização, pertençam a root ou ao usuário do próprio nó e que
o grupo e os demais usuários não tenham permissão de escrita nesses diretórios (um diretório acima do diretório de atualização
é aceito como exceção se pertencer a root e tiver o sticky bit ativado, como `/tmp`). Se algum diretório não atender a esses requisitos, o nó mantém a versão atual
em execução, sem instalar nem iniciar a nova versão. Nesse caso, "Meus nós" em Minha conta indica que a atualização falhou,
`cloudme-test-agent status` exibe `unsafe_bin_dir` (versões mais antigas exibem `download_failed`) e o log identifica o diretório inseguro.

## O que cada forma de instalação exige {#directories}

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
<!-- macos: on -->
- No **macOS**, o diretório de atualização é `/private/var/db/cloudme-test/bin` e pertence à conta própria do nó. Você não precisa fazer nada.
  Não altere o proprietário nem as permissões de `/private/var/db/cloudme-test`.
<!-- macos: end -->
- No **OpenWrt**, o script de inicialização cria `/tmp/cloudme-test` e define o usuário `cloudme-test` como proprietário do diretório. Você não precisa fazer nada.
- No **Android**, o diretório de atualização é `/data/adb/cloudme-test/bin` e o nó é executado como root. Por padrão no Android,
  `/data` pertence ao usuário `system` (uid 1000) e o grupo tem permissão de escrita (0771). O nó aceita essa permissão para o grupo
  apenas nesse diretório. Diretórios em que outros usuários podem escrever continuam sendo rejeitados. Todos os diretórios abaixo de
  `/data` são verificados conforme descrito acima.

## Pacotes deb / rpm {#packages}

O agente instalado por pacote também se atualiza automaticamente, com verificação de assinatura. As novas versões são baixadas para `/var/lib/cloudme-test/bin`
e executadas de lá, sem passar pelo apt / dnf. Por isso, aqui também é preciso montar `/var/lib` sem `noexec`. Uma atualização do pacote via apt / dnf
substitui `/usr/bin/cloudme-test-agent`. O agente inicia a mais recente das duas versões.

<!-- macos: on -->
## macOS: o que exige uma nova instalação {#macos-install-again}

Uma atualização substitui o programa que o nó executa, mas não o que o instalador colocou em `/Library/cloudme-test/bin`, que só um administrador pode alterar. Por
isso, em um Mac instalado com a versão 2.2.0, três novidades da versão 2.3.0 só chegam quando você [executa o instalador de novo](./install#macos-install), sem token.
O nó e suas configurações são mantidos.

- A opção [`--real-line`](./macos#real-line).
- Uma nova versão não é iniciada enquanto não for possível registrar o início dela porque o disco está cheio; nesse meio-tempo, a anterior continua em execução. Com a
  instalação antiga, uma nova versão com defeito pode deixar o nó offline até haver espaço no disco de novo.
- O comando `/Library/cloudme-test/bin/cloudme-test-agent`: `status` informa quando o programa não está em execução, e `run` se recusa a iniciar como root.

Todo o resto chega com a atualização.
<!-- macos: end -->

## OpenWrt 21.02: o que só chega com o pacote {#openwrt-package}

Uma atualização substitui o programa que o nó executa, mas não o pacote do OpenWrt com o qual ele foi instalado, e o script de inicialização faz parte desse pacote. Por isso, no OpenWrt 21.02, um [roteador que está há muito tempo sem reiniciar](./install#openwrt-install) precisa do pacote da versão 2.4.1 ou posterior. Para ver qual pacote está instalado:

```sh
opkg list-installed | grep cloudme-test
```

Para atualizá-lo, execute o instalador de novo, sem token. Se o roteador estiver há mais de 24 dias sem reiniciar, reinicie-o primeiro; caso contrário, enquanto o nó estiver em execução, o instalador não altera nada e informa isso.

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh
```

Se você instalou a página de configurações do LuCI, execute-o com `--luci`, que também atualiza essa página:

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --luci
```

O nó mantém a identidade e as configurações e fica offline por apenas alguns segundos. Se o opkg avisar que o arquivo de configuração `/etc/config/cloudme-test` é diferente, isso não é um erro: suas configurações não mudam.

## Quando uma versão tem um problema {#rollback}

Se uma versão apresentar um problema, só podemos reverter a atualização nos nós que instalaram essa versão há menos de 7 dias. Para os demais,
publicamos uma nova versão corrigida, que os nós instalam normalmente.

Um roteador OpenWrt que baixa o programa para a memória RAM a cada inicialização baixa novamente a versão anterior. Ele continua com ela
mesmo depois de reiniciar, até publicarmos uma versão corrigida ou até passarem esses 7 dias.
