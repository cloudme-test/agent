# Ferramentas e parâmetros

| Ferramenta | O que mede |
|---|---|
| Site (HTTP) | Cada nó faz uma requisição. O resultado inclui os tempos de resolução DNS, de conexão e de handshake TLS, o tempo até o primeiro byte, o tempo total, o status e os redirecionamentos. O tempo total abrange apenas o último salto, e o tempo de cada redirecionamento é exibido separadamente |
| Verificação de API | Uma requisição sua (método, cabeçalhos, autenticação, corpo) à sua API HTTP. Mostra se a resposta passa nas suas verificações de código de status, tempo, cabeçalhos, texto e campos JSON (veja [Verificação de API](./api-check)) | <!-- api-check: on -->
| Ping | Tempo de ida e volta e perda de pacotes ICMP |
| Ping contínuo | Um Ping por segundo durante 1 a 30 minutos (1 por padrão) ou até você clicar em Parar teste. Mostra como a latência e a perda de pacotes mudam. Os pontos são cobrados por minuto iniciado |
| TCPing | Tempo para estabelecer uma conexão TCP com uma porta |
| TCPing contínuo | Igual ao Ping contínuo, mas com uma conexão TCP por segundo a uma porta |
| DNS | O que o resolvedor local de cada nó retorna (até 256 registros por seção). Quando uma resposta aponta para a rede do próprio nó, aparece apenas a indicação de que ela foi ocultada |
| Traceroute | Todos os saltos até o alvo |
| MTR | Traceroute com perda de pacotes, latência e jitter por salto |
| CDN | A CDN à qual pertencem os endereços observados em cada local |
| Sequestro de DNS | Se há adulteração nas respostas DNS ou no conteúdo da página |
| IPv6 | Se o alvo pode ser resolvido, aceita conexões e entrega páginas completas via IPv6. O suporte pode ser total, parcial ou inexistente |
| DNS criptografado (DoH, DoT, DoQ) | Cada nó envia consultas a um resolvedor por DNS sobre HTTPS, DNS sobre TLS ou DNS sobre QUIC. O teste mede os tempos de conexão, de handshake TLS, da primeira consulta e das consultas na conexão aberta. Também registra o certificado e a resposta e verifica se há bloqueio ou interceptação do acesso ao resolvedor ou se o próprio resolvedor filtra a resposta (veja [DNS criptografado](#encrypted-dns)) |
| Comparar resolvedores | Cada nó consulta o mesmo nome em vários resolvedores: compara a velocidade e a concordância das respostas |
| TLS | Cada nó verifica o TLS do servidor. O teste mostra a versão, a cifra, o ALPN e a troca de chaves negociados, a cadeia de certificados e se ela passa na validação, a resposta OCSP anexada ao handshake, os carimbos de data e hora de transparência de certificados, o HSTS e quais versões de TLS, da 1.0 à 1.3, o servidor aceita. Também é possível verificar servidores de e-mail com STARTTLS (veja [Verificação de TLS](#tls-check)) |

O teste de Prontidão para IPv6 ainda não está disponível para monitores.

**Parâmetros comuns**

- **Família de endereços** — Ping, Ping contínuo, traceroute e MTR usam IPv4, a menos que você selecione IPv6 explicitamente.
- **Seleção de nós** — Escolha os continentes e, em seguida, os países e as regiões (Hong Kong, Macau e Taiwan aparecem como opções separadas
  na Ásia, e na China continental você pode restringir a seleção por província e ISP). Os nós são filtrados conforme sua seleção e depois distribuídos de forma uniforme
  entre os locais (geralmente país × cidade, ou província × rede na China continental).
- **Prazo** — Tempo limite por nó acrescido de 15 segundos. Os nós que não responderem até lá são marcados como "tempo esgotado".
- **Parar** — Fechar a página deixa o teste em execução. O botão Parar cancela o teste e é usado principalmente no Ping contínuo e no TCPing contínuo.

**Alvos recusados** — Endereços privados ou reservados (informados como IPs ou faixas de IP), domínios que constam de listas públicas de malware, nossa própria
infraestrutura e domínios excluídos dos testes a pedido de seus proprietários (veja [administradores de sites](../webmasters)).

Para cada nó com falha, o resultado mostra o motivo, que pode ser tempo esgotado, nó offline, recusa pelo alvo, falha de DNS, bloqueio por política ou limite do nó atingido.
Só há cobrança pelos nós que concluíram o teste com sucesso. Uma tarefa recusada por causa do limite do nó não é enviada a outro nó (veja
[API — nós ocupados](../api/#busy-nodes)).

## DNS criptografado {#encrypted-dns}

A ferramenta DNS criptografado testa diretamente um resolvedor, sem usar um site como alvo. Cada nó envia consultas DNS ao resolvedor por DNS sobre HTTPS
(DoH, RFC 8484), DNS sobre TLS (DoT, RFC 7858) ou DNS sobre QUIC (DoQ, RFC 9250). Use o seletor no topo da página para escolher o protocolo. Um teste em lote aceita
vários resolvedores, um por linha. Um teste comparativo coloca dois resolvedores lado a lado.

**O alvo é o resolvedor**

- **DoH** — Informe a URL `https://` do resolvedor, como `https://dns.example.com/dns-query`. Você pode usar um modelo de URL que termine em
  `{?dns}`. Esse sufixo é removido. Uma URL sem caminho recebe `/dns-query`. URLs com nome de usuário ou
  senha são rejeitadas. Redirecionamentos nunca são seguidos. Uma resposta 3xx é usada como resultado.
- **DoT e DoQ** — Informe `host[:port]`, usando um domínio ou um endereço IP. A porta padrão é 853 (TCP para DoT, UDP para DoQ).
  O DoQ só é executado em nós compatíveis: instalações em servidores, não em roteadores.
- A página oferece resolvedores públicos conhecidos. Você também pode informar seu próprio resolvedor. As regras para alvos recusados e os limites
  por alvo se aplicam ao host do resolvedor.
- Testes de endereços de resolvedores que aparentam ser privados são executados apenas em nós oficiais, assim como os testes HTTP com credenciais. É o caso de URLs DoH
  que tenham um ID de conta ou um token no caminho ou que incluam parâmetros de consulta adicionais. A mesma regra vale para hosts DoH, DoT ou DoQ que estejam sob um domínio
  atribuído pelo serviço de resolução a uma conta específica ou tenham um primeiro rótulo que pareça um token (16 ou mais dígitos hexadecimais, um UUID ou 20 ou mais
  caracteres com letras e dígitos misturados).

**Parâmetros da consulta**

- **Nome e tipo** — Informe um nome de domínio público (ou um endereço IP público para PTR) e escolha o tipo de registro entre A (padrão), AAAA,
  CNAME, MX, NS, TXT, SRV, PTR, CAA, SOA, HTTPS, SVCB, DS e DNSKEY. O nome passa pelas mesmas verificações aplicadas aos alvos. Nomes que recusamos
  testar e domínios excluídos dos testes a pedido dos proprietários também não podem ser consultados (veja
  [administradores de sites](../webmasters)).
- **Consultas** — São enviadas de 1 a 5 consultas (2 por padrão) em sequência na mesma conexão. A primeira inclui os handshakes de TCP e TLS.
  As demais reutilizam a conexão aberta e mostram quanto tempo um cliente que mantém a conexão leva por consulta.
- **DO e CD** — Definem o bit DNSSEC OK (solicita os registros DNSSEC) e o bit Checking Disabled (pede ao resolvedor
  que omita a validação).
- **NSID** — Solicita a identificação do servidor que respondeu (RFC 5001), o que revela a instância anycast. **Preenchimento** — Completa a consulta até que seu tamanho seja um
  múltiplo de 128 bytes (RFC 7830, RFC 8467). No site, as duas opções vêm ativadas. Pela API, elas ficam desativadas, a menos que você as
  ative.
- **Tempo limite** — De 1 a 15 segundos para a tarefa inteira, incluindo todas as consultas (10 segundos por padrão).
- **Somente DoH** — O método pode ser POST (`application/dns-message`, padrão), GET (`?dns=`) ou JSON (a
  API `application/dns-json` oferecida por alguns resolvedores opera sem EDNS, de modo que NSID, preenchimento e erros estendidos não se aplicam).
  A versão do HTTP pode ser auto, 1.1, 2 ou 3 (HTTP/3 só é executado em nós compatíveis instalados em servidores, sem suporte em roteadores). Você também pode informar um
  endereço IP de bootstrap para estabelecer a conexão diretamente, sem resolver o host da URL.
- **DoT e DoQ** — O nome TLS é enviado como SNI e conferido no certificado. Por padrão, usa-se o nome do host quando ele
  é um domínio. Para um endereço IP sem nome TLS, a conexão é feita sem enviar SNI, e o certificado precisa ser válido para esse endereço.

**Recursão completa (sem cache)**

Com essa opção, cada nó consulta um nome de uso único na nossa zona de medição, que substitui o nome que você informou. Dessa forma,
nenhuma resposta pode vir de um cache. O tempo medido é o da consulta com recursão completa feita pelo resolvedor, e a resposta pode ser conferida com exatidão.
Nosso servidor DNS autoritativo também identifica de onde vêm as consultas do resolvedor. Para cada nó, o resultado mostra apenas a rede (ASN) e o
local (país, região e cidade) dessa origem, sem jamais exibir um endereço ou dados de EDNS Client Subnet.
Essa informação é ocultada quando a origem está na rede do próprio nó (um resolvedor operado por quem hospeda o nó). A recursão completa ainda não pode ser usada em
monitores.

**O que cada nó mede**

- Os tempos de resolução do nome de host do próprio resolvedor usando o resolvedor do nó (etapa dispensada quando se usa um endereço IP ou um IP de bootstrap),
  de conexão (handshake QUIC no HTTP/3), de handshake TLS, da primeira consulta (latência do
  teste, incluindo os handshakes) e de cada consulta que reutiliza a conexão.
- O protocolo (HTTP/1.1, HTTP/2, HTTP/3, DoT ou DoQ), a versão do TLS, a cifra e o ALPN, a cadeia de certificados, o resultado da validação
  (com o motivo em caso de falha) e um hash da chave do certificado folha. Uma falha na validação da conexão também é registrada como resultado.
  O certificado dessa conexão pode vir de um dispositivo na rede do próprio nó. Nesse caso, só são mantidos o motivo da falha,
  o hash da chave e as datas de validade. O titular, o emissor e os nomes do certificado nunca são mantidos nessas conexões. Para um certificado
  validado, os nomes são preservados, exceto endereços e nomes que só existem em uma rede local. Esses nomes só são exibidos
  quando se sabe que o resolvedor usa a chave ou, na falta dessa referência, quando ela é a chave informada pela maioria dos nós do teste.
  Nos demais casos, a página informa "certificado diferente (possível inspeção TLS)" ou "certificado não confirmado por
  outros nós", porque um certificado de inspeção em que o nó confia (de uma empresa ou de um antivírus) revelaria o nome da rede do nó.
- Para DoH, o status HTTP, o Content-Type e o tamanho do corpo da resposta. O nó também verifica se o resolvedor oferece HTTP/3 (Alt-Svc).
- Da resposta, o código (NXDOMAIN, SERVFAIL e semelhantes contam como resultados, sem contar como falhas), os sinalizadores (AD e os
  demais), os registros (até 256), os erros estendidos de DNS (RFC 8914), o NSID e se a resposta recebeu preenchimento.

**Vereditos**

A página de resultados compara os nós do teste e atribui um veredito a cada um.

| Veredito | Significado |
|---|---|
| Consistente (`ok`) | A resposta foi comparada com a referência (com a resposta exata que esperamos no modo de recursão completa) e corresponde a ela |
| Suspeita de bloqueio (`blocked`) | O acesso ao resolvedor falhou neste nó e funcionou em outros nós do teste. A porta recusou a conexão, a tentativa de conexão com o endereço excedeu o tempo limite, a conexão foi redefinida assim que o nome do servidor TLS (SNI) foi enviado ou o DoH sofreu um bloqueio HTTP (403, 451 ou uma página no lugar de uma resposta DNS) |
| Suspeita de interceptação (`intercepted`) | A sessão TLS foi estabelecida com um terceiro. O certificado falhou na validação, e sua chave não é reconhecida como uma das apresentadas pelo resolvedor. Isso significa que a chave não foi observada por nossos nós oficiais nem passou na validação em pelo menos dois nós do teste fora da rede deste nó. Uma falha de validação por si só é insuficiente (alguns roteadores têm certificados raiz desatualizados). Um certificado expirado nunca conta para esse veredito (o relógio do roteador pode estar incorreto) |
| Filtrado pelo resolvedor (`filtered`) | O próprio resolvedor reteve ou reescreveu a resposta conforme sua política. O veredito se aplica a um erro estendido de DNS do tipo Blocked, Censored, Filtered ou Prohibited, a uma resposta NXDOMAIN para um nome que a referência resolve ou a um endereço de sinkhole, como 0.0.0.0 |
| Resposta inconsistente (`inconsistent`) | A resposta está fora da referência e não pertence à mesma rede nem à mesma CDN |

A referência é formada pelas respostas dos servidores autoritativos do nome e dos resolvedores públicos no início do teste (consultas A e AAAA).
No modo de recursão completa, a referência é a resposta exata que esperamos. O veredito "Consistente" só se aplica a respostas conferidas. Quando não é possível conferir uma resposta (outro tipo de
registro, falta de referência, resposta vazia, SERVFAIL ou REFUSED), ela fica sem veredito. Quando nenhum nó obtém
resposta, nenhum recebe o veredito "Suspeita de bloqueio", pois o resolvedor pode simplesmente estar indisponível para todos. Ainda é possível atribuir o veredito "Suspeita de interceptação" nesse caso, pois basta conhecer uma chave que o
resolvedor apresenta. O resumo de cada resolvedor informa quantos nós obtiveram
resposta, as medianas dos tempos da primeira consulta e das consultas que reutilizam a conexão, quantas respostas foram consistentes entre as que puderam ser conferidas, os
vereditos, se o resolvedor ofereceu HTTP/3 e uma pontuação de integridade de 0 a 100. A pontuação pondera a disponibilidade (50 %), a latência das consultas que reutilizam a conexão
(30 %) e a consistência (20 %). A consistência fica fora do cálculo quando nenhuma resposta pode ser conferida. A pontuação é apenas informativa. Os nós que obtiveram a mesma resposta são
agrupados para que você possa ver onde as respostas divergem.

**Pontos e monitores** — Um teste de DNS criptografado custa 2 pontos por nó. Você pode configurar monitores DoH, DoT e DoQ com as regras de alerta
"Nós com falha", "Latência acima do limite" (primeira consulta, incluindo os handshakes), "Certificado prestes a expirar" (certificado
do resolvedor) e "Respostas DNS alteradas".

## Verificação de TLS {#tls-check}

A Verificação de TLS analisa o TLS de um servidor a partir de cada nó. Informe o alvo no formato `host[:port]`, usando um domínio ou um endereço IP. A porta padrão é
443. Cada nó faz um handshake oferecendo as versões 1.0 a 1.3 do TLS e depois faz um handshake separado para cada outra versão, oferecendo uma por vez
(no máximo seis handshakes no total). O nó também envia uma requisição `HEAD /` sem seguir redirecionamentos para ler o cabeçalho
`Strict-Transport-Security`. Essa requisição é omitida em portas que não usam HTTP, como 993 ou 465, e em testes com STARTTLS.

- **Nome TLS** (opcional) — É enviado como SNI e conferido no certificado. Por padrão, usa-se o nome do host quando ele é um domínio.
- **STARTTLS** — A conexão começa com SMTP, IMAP ou POP3 e passa a usar TLS (portas padrão 587, 143 e 110). Esses testes são executados apenas em nossos
  nós oficiais. Em SMTP, o nó se identifica como `www.cloud.me` e encerra a conexão logo após o handshake, sem enviar e-mails nem fazer
  login. A porta 25 não é oferecida. Os nós cujo provedor de hospedagem bloqueia as portas de envio
  de e-mail (a DigitalOcean bloqueia 25, 465 e 587) ficam de fora das verificações dessas portas; a contagem de nós e o
  resultado informam isso.

Para cada nó, o resultado mostra a versão, a cifra, o ALPN e o grupo de troca de chaves, se a cadeia de certificados passa na validação, a data de expiração do
certificado folha, o status do OCSP e o HSTS. Os detalhes incluem a cadeia de certificados, a resposta OCSP e os carimbos de data e hora de
transparência de certificados. O resumo de cada servidor contabiliza, para cada versão, os nós que registraram aceitação, os que registraram recusa e os que não conseguiram determinar a resposta
(em algumas redes, dispositivos intermediários fazem a negociação de versões antigas falhar, sem que isso reflita a resposta do servidor). O resumo também agrupa os nós pelo certificado folha
que receberam, o que permite identificar um servidor de borda que ainda apresenta um certificado antigo. Os nomes dos certificados seguem a mesma
regra do DNS criptografado. Eles só são exibidos quando a chave é confirmada por nossos próprios nós ou pela maioria dos nós do teste em outras
redes.

**Pontos e monitores** — Uma verificação de TLS custa 3 pontos por nó. Também é possível configurar a verificação como monitor, com o mesmo custo em
pontos por execução. Nas execuções do monitor, não se envia uma solicitação para obter o cabeçalho HSTS, por isso as páginas de teste correspondentes
não exibem HSTS. As regras de alerta disponíveis são as seguintes.

- "Nós com falha" — Só se considera que um nó falhou quando o handshake não é concluído (falha de conexão, tempo limite excedido ou falha no
  STARTTLS). Uma falha na validação da cadeia de certificados não conta como falha do nó.
- "Latência acima do limite" — A regra usa o tempo do handshake de TLS. O gráfico de latência do monitor também mostra esse tempo.
- "Certificado prestes a expirar" — A regra usa a primeira data de expiração entre os certificados de folha que os nós receberam.
- "Alteração na chave pública do certificado" — Nas 3 primeiras execuções, o monitor aprende as chaves públicas usadas pelo servidor. O período de aprendizado
  dura pelo menos 1 hora. Depois disso, a regra gera um alerta se um nó receber uma chave pública fora do conjunto aprendido. Quando o certificado
  passa a usar uma nova chave pública, como ocorre em muitas renovações, aceite o certificado atual na aba "Visão geral" do monitor. O aprendizado
  das chaves recomeça na execução seguinte. Alterar o servidor, a porta, o nome do servidor TLS, a opção STARTTLS ou os nós também reinicia o aprendizado.
- "Falha na verificação do certificado" — A regra gera um alerta quando a cadeia de certificados não passa na validação em nós com chave pública
  confirmada (nome incorreto, emissor desconhecido ou cadeia inválida). Certificados expirados são tratados pela regra "Certificado prestes a expirar".
- "Sequestro, envenenamento ou bloqueio detectado" — A regra é acionada quando um nó recebe uma chave pública diferente das chaves de referência e o
  certificado não passa na validação. Isso pode indicar inspeção de TLS. As chaves públicas recebidas pelos nós oficiais são a referência, portanto a
  regra nunca é acionada quando se usam apenas nós oficiais. Monitores STARTTLS não podem usar esta regra.

O intervalo mínimo entre execuções de um monitor de servidor de e-mail (com STARTTLS ou em uma das portas 110, 143, 465, 587, 993 e 995) é de
5 minutos. A aba "Visão geral" do monitor também lista os certificados de folha que os nós receberam. Para cada certificado, mostra o período de
validade, a primeira e a última vez em que foi recebido e o número de nós em que passou na validação.
