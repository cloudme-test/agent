# Nós macOS

Como instalar, verificar e desinstalar o nó: [Instalar um nó](./install#macos).

## O que é necessário {#requirements}

- macOS 13 ou posterior, em um Mac com chip da Apple ou processador Intel. O instalador escolhe o programa certo. Testamos o nó no
  macOS 13, 15 e 27 com chip da Apple, mas ainda não em um Mac real com Intel: se algo não funcionar, escreva para support@cloud.me.
- A senha de um administrador do Mac, para instalar e para desinstalar.
- Um Mac que fique sempre ligado e não entre em repouso, como um Mac mini: [um Mac em repouso não ganha nada](#sleep).

## O que o instalador faz {#installer}

O `sudo` pede a senha do administrador porque o instalador adiciona ao sistema um serviço em segundo plano. Só o instalador é executado com
permissões de administrador; o nó, nunca. O instalador cria:

- a conta e o grupo `_cloudmetest`, ocultos e sem início de sessão: o nó é executado com essa conta;
- o serviço `me.cloud.test-agent` (`/Library/LaunchDaemons/me.cloud.test-agent.plist`), que inicia o nó quando o Mac é ligado e sempre que o nó para;
- `/Library/cloudme-test/`: o programa (`bin/`), as configurações (`etc/`) e o estado atual (`run/`);
- `/private/var/db/cloudme-test/`: a identidade do nó, os contadores de tráfego e as versões que ele baixa para se atualizar. Nenhuma outra conta
  consegue ler esse diretório;
- `/private/var/log/cloudme-test/`: o log.

O nó não tem janela nem ícone na barra de menus, e o instalador não altera nenhum ajuste do Mac. O macOS mostra o serviço como
`cloudme-test-agent` entre os itens de início de sessão (Ajustes do Sistema > Geral). Enquanto a chave dele estiver desativada ali, o nó não é executado.

Ao [desinstalar](./install#macos-uninstall), tudo isso é removido. Faça isso no Terminal, no próprio Mac: por SSH, o macOS não deixa o script excluir a conta
`_cloudmetest`, a menos que "Permitir acesso total ao disco para usuários remotos" esteja ativado no acesso remoto, em Ajustes do Sistema > Geral >
Compartilhamento. Nesse caso, o script remove todo o resto e informa o que ficou. Sempre fica uma pasta vazia que o próprio macOS criou para os
arquivos temporários da conta.

Se você excluir manualmente a conta `_cloudmetest` e o macOS der o número dela a outra conta, o instalador pedirá um novo token e o Mac passará a ser um novo
nó: essa outra conta pode ter lido a chave do nó antigo.

## Ainda sem notarização da Apple {#notarization}

Esta primeira versão para macOS não é notarizada, ou seja, a Apple não a verificou.

- **Com o comando de instalação**, você não percebe diferença. O macOS exige a notarização de arquivos que têm uma marca de download: os navegadores
  colocam essa marca, o `curl` não. O instalador compara o tamanho e o SHA-256 do programa com os valores publicados, e o nó só instala
  atualizações com a nossa assinatura de lançamento.
- **Se você baixar o programa pelo navegador** e tentar abri-lo, o macOS se recusará a executá-lo e informará que não consegue verificar se ele contém software
  malicioso. Use o comando de instalação. Não é preciso mudar os ajustes de segurança do Mac.

Pelo mesmo motivo, algumas versões do macOS indicam, junto ao item de início de sessão, que o desenvolvedor não foi identificado.

## Repouso {#sleep}

Enquanto o Mac está em repouso, o nó fica offline: não executa testes nem ganha créditos, nem por tarefas nem por horas online. Se o Mac estiver configurado
para entrar em repouso automaticamente, o instalador avisa, mas não muda o ajuste. Os breves momentos em que um Mac em repouso desperta sozinho não bastam para
um nó estável:

- **Mac de mesa**: em Ajustes do Sistema > Energia ("Economizador de Energia" no macOS 13), ative "Impedir o repouso automático quando a tela estiver desligada".
- **MacBook ligado ao adaptador de energia**: em Ajustes do Sistema > Bateria > Opções, ative "Impedir o repouso automático quando a tela estiver desligada e o
  computador estiver conectado ao adaptador de energia". Com a tampa fechada, o MacBook normalmente entra em repouso mesmo assim.

Quando o Mac desperta, o nó se reconecta sozinho. Um teste que estava em andamento quando o Mac entrou em repouso é cancelado, e nada do que ele mediu é informado. A tela pode se
desligar sem afetar o nó.

Se o FileVault estiver ativado, após uma reinicialização o disco permanece bloqueado até que alguém inicie a sessão. Só então o nó volta a funcionar.

## VPN e apps de proxy {#vpn}

- O nó mede pela conexão que o Mac usa. Se todo o Mac passa por uma VPN, o endereço IP, o local e o provedor do nó são os da VPN, e os resultados não dizem nada
  sobre a sua própria conexão. Quando um nó entra, verificamos se a saída dele é uma VPN ou um proxy, e os casos suspeitos passam por revisão manual
  (veja as [regras para nós](./rules#trial)). Em um Mac que fica sempre conectado a uma VPN, faça o nó
  [não passar por ela](#real-line) ou não hospede um nó nele.
- O nó não usa o proxy definido nos Ajustes do Sistema.
- Nos testes de DNS, "Resolvedor do nó" é o servidor DNS padrão do Mac, lido novamente a cada teste. Se uma VPN ou um app de proxy definir esse servidor, o teste
  mostrará as respostas do app.
- Alguns apps de proxy respondem às consultas DNS com endereços fictícios (fake IP, 198.18.0.0/15). O nó sinaliza isso nos resultados e não baixa
  atualizações desses endereços: inclua `www.cloud.me` nas exceções do app.

### A conexão do próprio Mac, mesmo com uma VPN ligada {#real-line}

Instalado [com `--real-line`](./install#macos-real-line), o nó envia tudo pela conexão do próprio Mac (Ethernet ou Wi-Fi) e nunca pela VPN. Nossos servidores
veem o seu endereço IP público real, e os resultados são os da sua própria conexão. Os outros apps continuam usando a VPN.

| VPN | O nó consegue evitá-la? | O que o nó faz |
|---|---|---|
| sing-box, mihomo (modo TUN) | Sim | Usa a conexão do próprio Mac |
| OpenVPN, wg-quick, com todo o tráfego na VPN | Não | Fica offline enquanto a VPN está ligada e depois se conecta sozinho |
| Um app de VPN com o kill switch ativado | Não | Fica offline enquanto a VPN está ligada e volta em cerca de um minuto depois |
| Uma VPN no roteador | Sem efeito | Funciona, mas com a saída da VPN |

Testamos esses quatro programas com IPv4 no macOS 13, 15 e 27. Não testamos outros apps de VPN, VPNs que levam só algumas redes, IPv6 nem um Mac gerenciado por uma organização.

- **Não use com a VPN da sua empresa ou escola.** Em um Mac gerenciado por uma organização, o instalador recusa a opção. Ele não consegue reconhecer todas essas
  VPNs: cabe a você saber se a sua é uma delas. Se o macOS não responder com clareza se uma organização gerencia o Mac, o nó continua offline e
  pergunta de novo.
- `status` ([como executar](./install#macos-check)) mostra `"real_line"`: o nome da conexão, por exemplo `"en0"`, ou `"unavailable: …"` com o motivo. Nesse caso, o nó
  fica offline e `"phase"` é `"no_real_line"`. O nó não consegue distinguir um kill switch de um firewall ou de um provedor que bloqueia nossos
  servidores, e tenta de novo pelo menos uma vez por minuto. Na conexão seguinte, informa o motivo aos
  nossos servidores em uma palavra, que eles não armazenam.
- Em um Mac com duas conexões, por exemplo Ethernet e Wi-Fi, o nó usa a primeira que chegar à internet na ordem do macOS (Ajustes do Sistema > Rede > "Definir
  Ordem dos Serviços") e passa para a seguinte quando ela cai. Para permitir só uma, indique-a no `agent.conf`, por exemplo `CMT_REAL_LINE=en1`, e
  [reinicie o nó](#settings).
- Para o DNS, o nó consulta então apenas o servidor que o macOS indica para essa conexão (o que o roteador informou ou o que foi digitado manualmente para ela), seja
  qual for o que uma VPN ou um app de proxy tenha definido no Mac. Se esse servidor for um programa do próprio Mac (127.0.0.1), a conexão será considerada indisponível. Essas
  consultas não são criptografadas, mesmo com DNS over HTTPS ou DNS over TLS configurado no macOS: esse servidor vê quais nomes o nó consulta: os dos destinos dos testes
  e os dos nossos próprios servidores, nunca os que você mesmo consulta. Os testes de DNS criptografado continuam criptografados, e seus outros apps mantêm o seu DNS criptografado.
- No máximo uma vez por hora, o nó compara, em uma página do endereço dos nossos gateways, a saída da conexão do próprio Mac com a habitual. Com uma VPN ligada, nossos
  servidores veem também o endereço da VPN, como em qualquer visita; o Mac não armazena nem informa nenhum dos dois. Se forem iguais, `status` e o log mostram
  `No other exit found (the VPN may be in the router)` (nenhuma outra saída encontrada; a VPN pode estar no roteador).

## O que o nó vê e o que ele nunca testa {#privacy}

- O nó é executado com uma conta própria e sem permissões de administrador. Ele não lê seus arquivos nem observa seus outros apps ou o que você faz na internet.
  Também não lê o número de série, o nome do computador, o nome de usuário, o nome da rede Wi-Fi nem o endereço de hardware.
  O que ele informa sobre o Mac está em [O que o agente informa](../privacy#hosted-nodes-what-the-agent-reports).
- Ele nunca testa a sua rede doméstica: um destino com endereço das redes do próprio Mac é recusado no Mac. Se o nó não conseguir determinar quais são essas
  redes, ele recusa todos os destinos. Os endereços e as rotas que ele lê para isso não saem do Mac.
- Ele só faz conexões de saída e não escuta em nenhuma porta.

## Testes {#tests}

Um Mac executa testes de velocidade do site, Ping, TCPing, DNS, DNS criptografado (DoH, DoT, DoQ), verificações de TLS, traceroute e MTR. Para IPv6, o Mac precisa
de uma conexão IPv6. Como em qualquer nó, você escolhe em "Meus nós" quais testes ele pode executar.

- Nos testes de velocidade do site, um Mac mostra o tempo de DNS que o próprio sistema levou. Quando o nome foi consultado pouco antes, esse tempo fica perto de
  0, porque o macOS se lembra dele. Os testes de DNS consultam o servidor diretamente e não são afetados.
- Quando o macOS informa que o nome do destino de um teste não existe, o nó consulta mais uma vez, sem criptografia, o servidor DNS da rede para descobrir o
  motivo. Ele não faz isso se DNS over HTTPS ou DNS over TLS estiver configurado no macOS, mas não consegue reconhecer a Retransmissão Privada do iCloud. Isso
  só diz respeito aos nomes dos destinos dos testes, nunca aos nomes que você mesmo consulta.
- O macOS limita quantas mensagens ICMPv6 recebe por segundo, e o limite varia de um Mac para outro. Quando um nó executa muitos traceroutes por IPv6 no mesmo momento,
  algumas respostas podem se perder, e um salto pode mostrar uma perda que não está na rota. No nosso teste com rotas de 15 saltos, 8 traceroutes ao mesmo tempo não
  perderam nada. No IPv4, não vimos essa perda.

## Configurações e log {#settings}

- O melhor é definir os limites em "Meus nós", em Minha conta. As configurações no próprio Mac ficam em `/Library/cloudme-test/etc/agent.conf`. Depois de alterá-las,
  reinicie o nó:

  ```sh
  sudo launchctl kickstart -k system/me.cloud.test-agent
  ```

- O log é `/private/var/log/cloudme-test/agent.log`, e o próprio nó limita o tamanho dele. Para ver as últimas linhas:

  ```sh
  tail -n 50 /private/var/log/cloudme-test/agent.log
  ```
