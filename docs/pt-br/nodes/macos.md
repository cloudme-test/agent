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
  (veja as [regras para nós](./rules#trial)). Não hospede um nó em um Mac que fica sempre conectado a uma VPN.
- O nó não usa o proxy definido nos Ajustes do Sistema.
- Nos testes de DNS, "Resolvedor do nó" é o servidor DNS padrão do Mac, lido novamente a cada teste. Se uma VPN ou um app de proxy definir esse servidor, o teste
  mostrará as respostas do app.
- Alguns apps de proxy respondem às consultas DNS com endereços fictícios (fake IP, 198.18.0.0/15). O nó sinaliza isso nos resultados e não baixa
  atualizações desses endereços: inclua `www.cloud.me` nas exceções do app.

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
