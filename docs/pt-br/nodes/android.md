# Nós Android

Como instalar, verificar e desinstalar o módulo: [Instalar um nó](./install#android).

## Arquivos e configurações {#settings}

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

Uma atualização do módulo preserva `/data/adb/cloudme-test/module.conf`,
incluindo suas alterações, pois o arquivo só é copiado para esse local na
primeira instalação do módulo. As configurações e observações da nova versão
estão na cópia do arquivo que fica no diretório do módulo,
`/data/adb/modules/cloudme-test/module.conf`.

## Bateria {#battery}

Na bateria e com a tela apagada, o celular entra em suspensão normalmente. A partir da versão v2.0.0, o nó o desperta por um
instante a cada 25 segundos, aproximadamente, para manter a conexão, e também para executar os testes. Assim, ele permanece online.
As versões anteriores ficavam offline na maior parte desse tempo. Isso consome um pouco de bateria. Com `WAKELOCK=off`, o nó não
desperta o celular e fica offline sempre que ele entra em suspensão. Com `WAKELOCK=always`, o celular nunca entra em suspensão,
o que aumenta de forma perceptível o consumo de bateria.

## Status {#status}

Para verificar o status, toque no botão "Ação" do módulo no Magisk ou execute
`su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh status'`.
A linha `network:` termina com `private_dns=`, que indica se o celular está
usando DNS particular nessa rede no momento (`off`, `opportunistic`,
`hostname`), mesmo quando esse estado difere da opção selecionada. Com a
opção "Automático", o valor exibido é `off` enquanto os servidores DNS da
rede não oferecerem suporte a DNS sobre TLS.

## Tráfego {#traffic}

Por padrão, um nó Android usa até **2 GB** de tráfego por mês. Você pode alterar o limite em "Meus nós" em Minha conta, até o
máximo de 30 GB. Por padrão, não há limite diário.

## DNS {#dns}

O nó resolve nomes usando os servidores DNS da rede atual (da operadora) e não usa o "DNS particular" do celular. Isso vale para
qualquer modo. Mesmo no modo "Nome do host do provedor de DNS particular", as consultas DNS do próprio nó e os testes de DNS com a
opção "Resolvedor do nó" usam os servidores DNS da rede, sem consultar o servidor DNS particular. O nó usa apenas os servidores DNS
para os quais a rede tem rota (em uma rede móvel que só oferece IPv4, ele resolve nomes mesmo que a operadora liste primeiro os
servidores IPv6). Se um servidor estiver inacessível, o nó consulta o próximo e, nas próprias consultas, faz o mesmo se um servidor
não responder. Se a rede não informar nenhum servidor DNS ou se nenhum deles responder, o nó usa resolvedores públicos
(223.5.5.5, 1.1.1.1) apenas nas próprias conexões com o servidor central. As medições não usam esses resolvedores como alternativa.

## Módulos anteriores à v2.0.0 {#channel}

O nó Android está no canal estável desde a versão v2.0.0. Antes disso, ele ficava no canal beta, e o módulo gravava `CMT_CHANNEL=beta` no arquivo `agent.conf`, com `# CMT_CHANNEL_SET_BY=installer` na linha logo acima. O módulo v2.0.0 e os posteriores removem essas duas linhas. Se você instalou um módulo anterior, baixe o módulo de novo e instale-o por cima do antigo. O celular continua sendo o mesmo nó. O módulo preserva o canal que você tiver configurado manualmente no `agent.conf`.

## Problemas conhecidos {#known-issues}

- Se todos os servidores DNS da operadora falharem, as consultas DNS do próprio nó passam a usar resolvedores públicos por 2 minutos.
  Se a rede bloquear esses resolvedores, a reconexão pode levar até 2 minutos a mais. Com o celular em suspensão, pode demorar ainda mais.
- Uma atualização do sistema Android pode remover o acesso root. Nesse caso, o nó permanece offline até que o celular volte a ter acesso root; depois disso, ele é iniciado automaticamente. Se os dados do celular tiverem sido apagados para isso, a identidade do nó também se perdeu: primeiro remova o nó antigo em "Meus nós", em Minha conta, e depois instale o nó novamente com um novo token.
