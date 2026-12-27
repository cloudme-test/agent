# Protocolo do agente

<!-- open-source: on -->

O agente é de código aberto sob a licença Apache-2.0. O repositório é `github.com/cloudme-test/agent`, e o protocolo é definido no diretório `proto/` desse repositório (tipos em Go e JSON Schema). Veja o resumo a seguir.

<!-- open-source: end -->
<!-- open-source: off -->

A seguir está um resumo do protocolo entre os nós e os gateways.

<!-- open-source: end -->

1. **Registro** (apenas na primeira inicialização) — O agente gera sua própria chave Ed25519 e envia por POST o token de instalação de uso único, a
   chave pública, sua versão, a plataforma, o sistema operacional e a arquitetura para `https://www.cloud.me/api/agent/register`,
   que retorna o ID do nó. A partir daí, o agente se autentica com essa chave e deixa de usar o token.
2. **Inicialização** — O agente lê `https://www.cloud.me/api/agent/bootstrap` (ou a cópia em cache) para obter a lista de gateways e o ponto de entrada alternativo.
3. **Seleção do gateway** — O agente mede a latência dos gateways e se conecta ao mais rápido em `wss://<gateway>/v1/ws`. Se a conexão pelo nome falhar,
   ele tenta se conectar pelos endereços IP dos gateways (com verificação dos certificados por pinagem de chave pública) e só então recorre ao ponto de entrada alternativo.
4. **Negociação inicial** — O agente envia `hello` (ID do nó, versão, plataforma, sistema operacional, arquitetura, canal, modelo da CPU ou da placa, memória total,
   capacidades, resultados que ainda aguardam confirmação de entrega e a atualização malsucedida mais recente) → recebe um nonce → assina o nonce
   com sua chave → recebe `welcome` e a configuração.
   A partir da versão 1.5, o agente pode listar em `hello` (no campo `features`) os recursos do protocolo que suporta. Se o agente
   listar `handshake_park`, o gateway não recusa de imediato a negociação inicial quando fica momentaneamente sem comunicação
   com a central. Ele envia `park` (`max_ms` indica quanto tempo essa conexão ainda pode esperar, com um limite total de 20 segundos
   por padrão) e repete o envio a cada 5 segundos. Assim que a central volta a responder, o gateway prossegue na mesma conexão.
   Se a espera começou após `hello`, o gateway envia o nonce. Se começou após a assinatura, envia um novo nonce, que o agente
   assina mais uma vez. Se a central não voltar a responder a tempo, o gateway recusa a negociação inicial como antes. Os agentes
   que não listam o recurso e os gateways que não o reconhecem funcionam como antes.
5. **Tarefas** — O agente verifica cada tarefa (capacidades, limites e política de destinos) e responde com `ack` e depois com `result`, que contém
   a medição e a carga média de 1 minuto ao término da tarefa. Em caso de falha, o resultado traz um código de erro em `code` e, a partir da versão
   1.0.1, pode trazer um motivo mais específico em `reason`. Por exemplo, `tls_reset` indica que a conexão TCP foi estabelecida e depois redefinida
   durante a negociação TLS. O significado de `code` permanece o mesmo. Se o receptor não reconhecer um `reason`, ele se baseia em `code`. Depois de
   armazenar o resultado, o gateway responde com `result_ack`. A partir da versão 1.2, os resultados de Ping e DNS registram o instante de
   recebimento de cada resposta com a marca de tempo do kernel, quando disponível, e indicam a origem em `rx_clock` (`kernel`, `user` ou
   `mixed`). Assim, quando o nó está sob carga, seu atraso de escalonamento não é somado ao tempo de ida e volta.
   Até receber a confirmação do gateway, o agente mantém o resultado e o reenvia após se reconectar. A versão 1.3 do protocolo acrescenta campos opcionais
   aos resultados. `rx_clock` passa a constar nos resultados de traceroute, MTR e TCPing. `tcp_rtt_us` traz a medição feita pelo próprio kernel do tempo de
   ida e volta no estabelecimento da conexão TCP, junto aos tempos do TCPing e da conexão HTTP. `verified` e `leaf_spki` (o hash SHA-256 da
   chave pública do certificado de folha) constam nos dados da sessão TLS de um resultado HTTP. Nos resultados de DNS criptografado,
   `bootstrap_class` indica como o resolvedor do próprio nó respondeu à consulta pelo nome de host do resolvedor. Se a conexão com os
   endereços retornados falhar, eles acompanham o resultado (todos são do resolvedor e ficam ocultos).
   A partir da versão 1.3.1, esses endereços também acompanham o resultado quando todos os endereços que o nó poderia testar pertencem à rede do próprio nó
   (`refused_local` indica que o resolvedor opera um servidor na rede em que o nó está hospedado e que, nesse caso, não há veredito). Nos resultados de DNS,
   `synthetic` indica que o resolvedor do próprio nó respondeu com um endereço de um resolvedor que usa endereços IP fictícios ou de um NAT64 local (198.18.0.0/15,
   64:ff9b:1::/48), e os registros são enviados tal como foram recebidos. Em agentes mais antigos, consultas desse tipo falhavam com `internal`. Os agentes que
   enviam esse indicador informam a capacidade `dns_synthetic`. A central só mantém uma resposta desse tipo se ela for idêntica à resposta que
   a própria central deu para um nome de uso único. Como antes, cada uma das demais respostas desse tipo conta como uma falha do nó. Os agentes que
   não enviam esses campos e os receptores que não os reconhecem continuam funcionando como antes.
   A partir da versão 2.4.0, os tempos que têm `dns_ms` podem trazer mais dois campos. `dns_wait_ms` é o tempo que o nó tinha esperado pelos próprios
   servidores de nomes antes de fazer a consulta que foi respondida; esse tempo não está nem em `dns_ms` nem em `total_ms`. `dns_clock` diz o que é
   `dns_ms` quando não é simplesmente o tempo da consulta à resposta: `answer`, a espera foi descontada; `unsure`, pode conter uma espera que não dá para
   distinguir; `earlier`, não houve consulta, porque uma requisição anterior do mesmo teste já tinha o endereço. Em um teste de DNS com o resolvedor do
   próprio nó, `dns_wait_ms` fica ao lado de `time_ms`, e `system_server` é a posição do servidor que respondeu: um número a partir de 2,
   omitido quando foi o primeiro. Os endereços dos servidores de nomes do nó nunca são enviados.
6. **Sinal de vida** a cada 25 segundos — O agente informa a carga média de 1 minuto, a memória em uso, o número de tarefas em execução, o tamanho dos resultados pendentes de envio,
   há quanto tempo está em execução, o tráfego do dia e do mês atual e o limite em vigor. A partir da versão 1.2, aproximadamente
   uma vez por hora (e uma vez após a inicialização), o sinal de vida também inclui uma medição do desempenho do próprio agente no campo opcional `perf`.
   Ela inclui o número de CPUs, os tempos de CPU de uma negociação TLS e da análise de um cabeçalho de resposta, o atraso de escalonamento,
   o tempo que excedeu a duração programada de uma pausa de 1 ms e a carga durante a medição. A central usa esses dados para estimar quanto tempo o processamento
   do próprio nó pode ter acrescentado aos resultados. A versão 2 da medição (`"v": 2`) também informa a cauda da distribuição do atraso de
   escalonamento, com o percentil 99 e a proporção de amostras com atraso superior a 1 ms. A central aceita as versões 1 e 2.
   A partir da versão 2.4.0, o primeiro sinal de vida de uma sessão, o primeiro após cada mudança e um a cada hora, aproximadamente, trazem no campo
   opcional `dns` o estado dos servidores de nomes que o nó usa, `{"v": 1, "servers": [...]}`. De cada servidor: a posição na lista (`n`, a partir de 1), onde
   está (`net`: `loopback`, `private` ou `public`), o estado (`state`: `ok`, responde; `lossy`, 5% ou mais de pelo menos 20 consultas perdidas; `silent`, não
   responde), as consultas recebidas na última hora (`asked`), quantas ficaram sem resposta (`lost`) e a mediana do tempo de
   resposta (`ms`, omitida quando não houve nenhuma). Ele não contém endereços nem os nomes consultados. Um gateway que não conhece o campo o ignora.
7. **Atualizações** — As informações de atualização são assinadas, e o agente verifica a assinatura antes de substituir a própria versão.
8. **Sondagens de latência** — Uma vez logo após iniciar e depois aproximadamente a cada 6 horas, o agente abre uma conexão breve em `wss://<gateway>/v1/rtt-probe` com cada
   gateway da sua lista, inclusive com aquele ao qual já está conectado. Ele envia `hello` (sem os IDs dos resultados nem o relatório
   de atualização), assina o nonce do gateway e aguarda que o gateway encerre a conexão. A mensagem assinada difere da usada na
   negociação da sessão, de modo que nenhuma das assinaturas pode ser usada no lugar da outra. O gateway mede e registra o tempo de ida e volta.
   O agente não faz nem informa medições. Enquanto um gateway não tiver aceitado nenhuma sondagem, uma que falhe é repetida mais cedo, na primeira vez após cerca de 15 minutos.
9. **Alterações na lista de gateways** — A configuração inclui a versão da lista. Quando ela muda, o agente busca novamente os dados de bootstrap
   e, se necessário, passa para um novo gateway em um momento escolhido ao acaso dentro de um intervalo de algumas dezenas de minutos.

**Tipos de teste e capacidades.** Cada tarefa especifica seu tipo, que pode ser `http`, `ping`, `tcping`, `dns`, `trace`, `mtr`, `ping_stream`,
`tcping_stream`, `pollution_probe` e, a partir da versão 1.2.0, `doh` e `dot` (DNS sobre HTTPS e DNS sobre TLS, em que o destino
é o resolvedor e o nome e o tipo da consulta são parâmetros). Cada tipo tem um JSON Schema para os parâmetros e outro para o resultado (por
exemplo, `params-doh.json` e `result-doh.json`). Em `hello`, o agente lista suas capacidades, como `ipv6`, `http3`
e `raw_socket`. A partir da versão 1.2.0, o agente sempre informa `doh` e `dot`, e a central só envia tarefas desses tipos a agentes que
informam essas capacidades (uma consulta DoH por HTTP/3 também exige `http3`). A partir da versão 1.3.0, também está disponível o tipo `doq` (DNS sobre QUIC, RFC 9250, com os
parâmetros de `dot`, o mesmo formato de resultado dos tipos de DNS criptografado e a capacidade `doq`, disponível apenas em compilações para servidor). A central
só envia tarefas desse tipo a agentes que informam `doq`. A partir da versão 1.3.0, o agente também executa o teste `tls` para inspecionar o TLS de um servidor
(o destino é `host[:port]`). Primeiro, faz uma negociação oferecendo as versões de TLS 1.0 a 1.3 e informa os dados da sessão, a cadeia de certificados, a resposta OCSP
grampeada e as marcas de tempo assinadas dos certificados tal como foram recebidos. Depois, faz uma negociação para cada uma das demais versões de TLS,
oferecendo cada uma isoladamente, com no máximo seis negociações ao todo. Com o parâmetro `starttls` (`smtp`, `imap` ou `pop3`), cada conexão começa com um pedido
ao servidor de e-mail para iniciar o TLS. No SMTP, o agente se identifica como `www.cloud.me`, não envia e-mails nem endereços, não faz login e se despede
logo após a negociação. A central envia tarefas com `starttls` apenas a nós oficiais e tarefas do tipo `tls` apenas a agentes que informam a capacidade `tls`.
A configuração lista os tipos que o nó aceita
(se `allowed_kinds` estiver vazio, são aceitos todos os tipos, exceto os exclusivos de nós oficiais, que precisam ser indicados). O agente recusa qualquer outro tipo e ignora os tipos da lista que
não reconhece.

<!-- api-check: on -->
**Verificações de API.** A partir da versão 2.1.0, o agente também executa `api`, uma requisição de um membro à sua própria API HTTP (o destino é a URL; o método, os cabeçalhos, o corpo e
as verificações são parâmetros). A capacidade é `api`, e as compilações para roteadores não a têm. O próprio agente avalia as verificações e informa se cada uma foi atendida,
se a requisição foi enviada por inteiro e, se for pedido, os primeiros 4 KB do texto da resposta. Uma tarefa cuja requisição pode alterar dados traz a marca `once`:
o agente envia essa requisição no máximo uma vez e nunca a repete depois de um erro, e recusa a tarefa com `stale_task` se ela foi emitida antes de o agente iniciar ou há mais de 15 segundos.
<!-- api-check: end -->

**Categorias de tipos de teste.** A central decide quais tipos entram na configuração de um nó. Os tipos padrão são executados em todos os nós cujos
proprietários não restringiram os tipos, e um novo tipo padrão chega a esses nós assim que o agente oferece suporte a ele. Se o
proprietário tiver selecionado tipos em uma lista, mantém exatamente essa seleção. Os tipos que exigem ativação explícita só são executados em um nó da comunidade
quando seu proprietário os seleciona. Os tipos exclusivos de nós oficiais nunca são executados em nós da comunidade.
Atualmente, todos os tipos são padrão (inclusive `doq` e `tls`). <!-- api-check: off -->
Atualmente, `api` é o único tipo exclusivo de nós oficiais, e todos os outros são padrão. <!-- api-check: on -->
Tarefas que precisam ficar restritas a nós oficiais,
como requisições HTTP ou URLs DoH que contenham credenciais, são encaminhadas individualmente.

Antes de executar qualquer tarefa, o agente verifica o destino e recusa endereços privados ou reservados e endereços na sua própria rede local
(se um nome também apontar para um endereço privado ou reservado, o agente não testa esse nome em nenhum dos seus endereços. A partir da versão 1.3.1,
o agente ignora os endereços da rede local do próprio nó e testa o nome nos demais endereços públicos para os quais ele aponta). O
User-Agent de toda requisição HTTP começa com `CloudMeTest/` (inclusive nas consultas DoH, que nunca seguem redirecionamentos). Em uma tarefa de DNS criptografado,
o agente se conecta apenas ao endereço verificado do resolvedor.

Para saber quais dados o agente informa, quais são públicos e por quanto tempo são mantidos, consulte [Privacidade e retenção de dados](./privacy).
