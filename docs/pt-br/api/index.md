# API aberta

O site e a API aberta usam os mesmos endpoints com o prefixo `/api/v1`. Consulte a [referência da API](./reference).

## Autenticação {#authentication}

- Em Minha conta, na seção "Chaves de API", você pode criar até 5 chaves por conta. Cada chave é exibida na íntegra uma única vez.
  O servidor armazena um hash da chave.
- As permissões disponíveis são somente leitura, execução de testes, gerenciamento de monitores e canais de notificação, e gerenciamento de nós. Você pode vincular uma chave a uma lista de endereços IP permitidos.
- Envie a chave em todas as requisições usando o cabeçalho abaixo.

```http
Authorization: Bearer <your API key>
```

As chamadas à API dispensam a verificação em duas etapas. O uso da API exige uma conta.

## O primeiro teste em três comandos {#first-test}

Primeiro crie uma chave com a permissão “Executar testes”. A etapa 1 responde com o `id` do teste; coloque-o no lugar de `TEST_ID`.

```sh
export CMT_API_KEY=cmt_...

# 1. Inicie o teste
curl https://www.cloud.me/api/v1/tests \
  -H "Authorization: Bearer $CMT_API_KEY" -H 'Content-Type: application/json' \
  -d '{"kind": "ping", "targets": ["example.com"],
       "selection": {"regions": ["country:JP"], "count": 5}}'

# 2. Receba os resultados em tempo real
curl -N https://www.cloud.me/api/v1/tests/TEST_ID/events \
  -H "Authorization: Bearer $CMT_API_KEY"

# 3. Salve-os como tabela
curl -o results.csv 'https://www.cloud.me/api/v1/tests/TEST_ID/export?format=csv' \
  -H "Authorization: Bearer $CMT_API_KEY"
```

Todas as operações, com seus campos e um exemplo, estão na [referência](./reference).

## Cota {#quota}

- A API compartilha com o site os pontos da janela de 5 horas e da janela de 7 dias. Quando os pontos de qualquer uma delas se esgotam, passam a ser usados créditos de teste.
- Também há um limite de requisições por minuto, com valor padrão de 60.
- Também há um limite de [hosts e portas diferentes](../guide/limits) por hora. Acima dele, o teste retorna 429 `too_many_hosts` ou `too_many_ports`, e `details.available_at` informa quando ele pode ser iniciado.
- Ao redefinir a senha, todas as chaves de API são revogadas. Ao alterá-la também, a menos que você escolha mantê-las. Avisamos por e-mail.
- Cada resposta informa a cota restante nos cabeçalhos `X-Quota-5h-Remaining`, `X-Quota-5h-Reset`, `X-Quota-7d-Remaining` e `X-Quota-7d-Reset`.

## Como iniciar um teste e receber resultados em tempo real {#starting-a-test-and-live-results}

1. `POST /api/v1/tests` inicia um teste e retorna seu ID.
2. `GET /api/v1/tests/{id}/events` transmite os resultados por SSE. Ao se reconectar, envie `Last-Event-ID`. No início de cada conexão,
   os resultados armazenados são reenviados. Use `task_id` para eliminar duplicatas.
3. `GET /api/v1/tests/{id}` retorna os resultados, e `GET /api/v1/tests/{id}/export?format=csv|json` os exporta.
4. `POST /api/v1/tests/{id}/cancel` interrompe um teste, principalmente no caso de Ping contínuo.

Ping, Ping contínuo, traceroute e MTR usam IPv4 por padrão quando a família de endereços não é informada. Para usar IPv6, selecione-o explicitamente.

Para selecionar nós com `selection.regions`, use `continent:XX`, `country:XX` (Hong Kong, Macau e Taiwan têm entradas próprias) e
`cn:<province>`. Um nó é selecionado se corresponder a pelo menos uma das entradas. A Ásia (`continent:AS`) inclui a China continental, Hong Kong, Macau e
Taiwan. Os aliases `cn` (China continental), `hmt` (Hong Kong, Macau e Taiwan) e `overseas` (todos os demais locais) mantêm
o mesmo significado. `continent:AS-legacy` pode aparecer em monitores salvos antes da v1.1. Esse valor representa a Ásia sem CN/HK/MO/TW e
só pode ser mantido em configurações em que já existe. `selection.isps` aceita operadoras da China continental. A opção `other` identifica um nó sem
operadora da China continental. Isso inclui a maioria dos nós fora da China continental (um nó no exterior que usa a rede de uma operadora da China continental, como é comum em Hong Kong,
fica associado a essa operadora) e os nós de outras redes na China continental.

`selection.networks` (v1.4.1) seleciona nós com base no valor que `GET /api/v1/nodes` retorna no campo `network` de cada nó. Esse valor é um ID de operadora da tabela de operadoras (por exemplo, `digitalocean`, `vultr`, `hkbn` ou `comcast`) ou `AS<number>` para um AS cuja operadora é informada nos dados do nó (`NodeInfo.isp`). Esse último formato se aplica aos AS que não constam na tabela de operadoras ou aos quais um administrador atribuiu um nome próprio. O campo `network_kind` indica o tipo de rede. Os nós de um provedor de nuvem (`cloud`) são usados independentemente de onde estejam. Para uma operadora de rede (`carrier`), só são usados os nós localizados fora da China continental. Os nós dessa operadora na China continental são selecionados com `selection.isps`. Quando `selection.isps` também é informado, são usados os nós que atendem a pelo menos um dos dois critérios. O valor de rede de um nó pode mudar. Ele passa a ser `AS<number>` quando um administrador dá um nome ao AS do nó e volta a ser um ID de operadora se esse nome for removido. Ele também passa a ser um ID de operadora quando esse AS é incluído na tabela de operadoras. Por isso, consulte o valor na lista de nós e evite armazená-lo. Um monitor mantém os valores de rede com os quais foi salvo (é possível salvá-lo sem alterações, pausá-lo e retomá-lo). Se for informado um ID de operadora desconhecido, a requisição é rejeitada com `invalid_request`. O uso de `AS<number>` para um AS que já consta na tabela de operadoras também é rejeitado. Nesse caso, `details.reason` contém `network_is_operator` e `details.operator` informa o ID de operadora a ser usado. Se um administrador tiver dado um nome a cada AS de uma operadora, o ID dessa operadora também é rejeitado. Nesse caso, `details.reason` contém `network_renamed` e os valores `AS<number>` a serem usados são informados em `details.networks`. Por enquanto, os nós com `broad_only` só são usados em seleções amplas. Eles ficam de fora das seleções por `cn:<province>`, `selection.isps`, `selection.networks`, `selection.node_ids` ou `selection.reuse_test_id`. Um nó com `kinds` só aceita os tipos de tarefa listados (o responsável pela hospedagem restringiu os tipos ou o nó é novo e só aceita `http`, `dns`, `tcping` e `ping`). Um teste só usa o nó se ele aceitar todos os tipos de tarefa necessários. O teste `cdn` exige `dns` e `http`, e o `hijack` exige `dns`, `pollution_probe` e `http`. O teste `tls` exige `tls` e `http`, e o `ipv6check` exige `dns`, `http` e `ping`. Um nó sem `kinds` aceita todos os tipos de tarefa. Clientes que não reconhecem esses campos os ignoram e omitem `selection.networks` na requisição.

## Testes de DNS criptografado {#encrypted-dns-tests}

Quando `kind` é `doh` (DNS sobre HTTPS), `dot` (DNS sobre TLS) ou `doq` (DNS sobre QUIC), o teste consulta um resolvedor. O [guia de ferramentas](../guide/tools#encrypted-dns)
explica o que é medido e o significado dos vereditos. O alvo é o resolvedor, indicado por uma URL `https://` para DoH ou por `host[:port]` para DoT e DoQ
(porta padrão 853). Um teste em lote aceita vários resolvedores, e um teste de comparação aceita dois.

```json
{"kind": "doh", "mode": "batch",
 "targets": ["https://dns.example.com/dns-query", "https://doh.example.net/dns-query"],
 "params": {"name": "example.com", "type": "AAAA", "count": 3, "method": "post", "http_version": "auto"}}
```

- `params` segue os esquemas `params-doh.json` e `params-dot.json` do protocolo dos agentes e inclui `name`, `type` (`A` por padrão, com suporte também a
  `HTTPS`, `SVCB`, `DS` e `DNSKEY`), `count` de 1 a 5 (padrão 2), `do`, `cd`, `nsid` e `padding` (os quatro desativados por padrão) e
  `timeout_ms` de 1000 a 15000 (padrão 10000). Para `doh`, inclui também `method` (`post` por padrão, com `get` e `json` como opções),
  `http_version` (`auto`, `1.1`, `2` ou `3`, com `3` disponível apenas em nós com HTTP/3) e `resolve_ip`. Para `dot` e `doq`, inclui também `tls_name`.
- `"recursion": true` ativa a recursão completa (sem cache). Cada nó consulta um nome de uso único que substitui o valor de `name`. A
  central determina o uso do modo sem enviar o sinalizador aos nós. Se o servidor não oferecer esse modo, ele retorna
  `invalid_request` com `details.reason` igual a `recursion_unavailable` (`GET /api/v1/encdns/resolvers` informa se o modo está
  disponível). Monitores não podem usar esse modo.
- `name` está sujeito às mesmas regras aplicadas ao alvo de um teste de DNS, incluindo a exclusão (opt-out) a pedido dos proprietários de sites.
- Um resolvedor privado é testado apenas em nós oficiais, e o resumo do teste inclui `official_only: true`. São considerados privados os resolvedores DoH cuja URL contém
  um ID de conta ou um token no caminho, ou parâmetros de consulta adicionais, assim como os resolvedores DoH, DoT ou DoQ cujo host (ou `tls_name`) pertence a um
  domínio específico da conta no serviço de resolução ou tem um primeiro rótulo que se parece com um token (16 ou mais dígitos hexadecimais, um UUID ou uma sequência
  de 20 ou mais caracteres que mistura letras e dígitos).
- Nos resultados, `result` segue `result-doh.json` / `result-dot.json`. A latência do teste é dada por `timing.cold_ms`, que mede o tempo da
  primeira consulta, incluindo as negociações de conexão. Os novos valores de `error_reason` são `dns_malformed` (a resposta não era uma mensagem DNS
  correspondente à consulta enviada), `doh_status` (o status HTTP foi diferente de 200, inclusive em caso de redirecionamento) e `doh_not_dns` (status 200
  com um corpo que não é uma resposta DNS, muitas vezes uma página de bloqueio). Um código de resposta como `NXDOMAIN` conta como resultado válido.
- `verdict` pode ser `ok`, `blocked`, `intercepted`, `filtered` ou `inconsistent`. Os códigos de motivo ficam em `reasons` (o texto na interface é identificado por
  `encdnsReason.<code>`). `port_refused`, `ip_timeout`, `conn_reset` (conexão redefinida antes do início do TLS, a partir da versão 1.3.1), `sni_reset` (conexão redefinida após o envio do nome do servidor TLS) e `http_blocked` indicam bloqueio. `cert_untrusted` e
  `cert_unknown_key` indicam interceptação. `ede_blocked`, `nxdomain_vs_baseline` e `sinkhole_answer` indicam filtragem.
  `outside_baseline` indica inconsistência. `ok` significa que a resposta foi verificada e é consistente. Uma resposta que não pôde ser
  verificada (tipo de registro sem referência, resposta vazia ou SERVFAIL) fica sem `verdict`. A partir da versão 1.3.0 dos agentes, há mais dois
  motivos de `blocked` que vêm da consulta do nome de host do resolvedor feita pelo próprio nó (`result.bootstrap_class`).
  `dns_poisoned` indica uma resposta com endereço privado ou com endereço público fora das redes do resolvedor ao qual o nó não conseguiu se
  conectar. Uma resposta com endereço na faixa 198.18.0.0/15 (um IP fictício de proxy) fica sem veredito. `dns_failed` indica NXDOMAIN ou SERVFAIL
  nessa consulta quando um nó de outra rede obteve uma resposta.
- Quando uma sessão TLS não passa na verificação, os certificados em `result.tls.certs[]` mantêm apenas `not_before` e `not_after` (`subject` e
  `issuer` ficam vazios e `sans` é omitido). Os campos `verify_error` e `leaf_spki` são preservados.
- `answer_digest` identifica o grupo ao qual pertence a resposta do nó. `egress` (somente na recursão completa) indica de onde as consultas que o resolvedor faz para
  esse nó chegaram ao nosso servidor autoritativo. O campo informa `asn`, `country_code`, `region_code` e `city_geoname_id`, ou apenas
  `hidden: true` quando a origem é a própria rede do nó. O campo nunca inclui um endereço.
- `GET /api/v1/tests/{id}` acrescenta `encdns.targets[]`, um resumo de todos os resultados do teste por resolvedor. O resumo inclui `nodes`,
  `answered`, `median_cold_ms` e `median_reused_ms` (-1 quando não há valor), `checked` (número de respostas que puderam ser verificadas)
  e `consistent` (quantas delas são consistentes), `verdicts` e `reasons` (contagens), `alt_svc_h3`, `health_score` (apenas para exibição),
  `recursion` e `answer_groups[]` (com `digest`, `rcode`, `answers` como até 20 strings ordenadas no formato `"TYPE data"` e
  `nodes`).
- `GET /api/v1/encdns/resolvers` lista os resolvedores públicos que o site oferece como opções predefinidas e retorna `recursion`, que indica se a
  recursão completa está disponível.

## Rede dos endereços de um resultado {#network-of-the-addresses-in-a-result}

Para um teste concluído, `GET /api/v1/tests/{id}` (e a exportação em JSON) acrescenta `bgp` com a rede dos endereços públicos
nos resultados do teste (saltos da rota, endereços resolvidos, respostas de DNS, nós de CDN e registros de um relatório de
Prontidão para IPv6), conforme os dados que bgp.cloud.me tinha quando o teste terminou. As informações ficam armazenadas com
o teste, de modo que um link compartilhado e o histórico mostram os mesmos dados da primeira visualização. É apenas um acréscimo. Nenhum campo existente é alterado.

- `bgp.ips` mapeia um endereço (em texto canônico, na forma IPv4 para um endereço IPv6 com mapeamento IPv4) para sua rota,
  com `asn`, `prefix`, `country` e `rpki_status` (`valid`, `invalid` ou `not_found`, omitido quando o status é desconhecido).
- `bgp.asns` mapeia um número de AS (uma string decimal) para seus nomes em `as_name` e `as_name_i18n` (por idioma), em uma única entrada,
  independentemente de quantos endereços o AS tenha. Para exibir um nome no idioma L, use `as_name_i18n[L]` ou, na ausência desse valor, `as_name_i18n.en`. Se esse valor também estiver ausente, use `as_name`.
- Um endereço que não consta em `bgp.ips` não tem informações (o site não o roteia ou não pôde ser consultado).
  Não exiba nada para esse endereço.
- As informações são acrescentadas após a conclusão do teste, em até cerca de 30 segundos (geralmente em poucos segundos).
  Enquanto estão pendentes, `bgp_pending` é `true`. Isso indica que o teste está concluído, que não é uma execução de monitor,
  que terminou na última hora e que as informações ainda não foram gravadas.
  `bgp_pending` só tem significado para um teste concluído (com `summary.finished_at` definido). Consulte o teste novamente
  aproximadamente a cada 2 segundos enquanto `bgp_pending` for `true`, mas, se ainda estiver `true` após cerca de um minuto
  (cerca de 30 consultas), pare de consultar, exiba as informações disponíveis e só volte a consultar quando o usuário
  recarregar a página.
  Quando for `false` (ou estiver ausente), não consulte o teste novamente para obter essas informações.
  Um endereço que não consta em `bgp.ips` não tem informações. Não exiba nenhum marcador provisório como "carregando".
- Uma execução de monitor nunca tem informações de BGP. `bgp` é omitido e `bgp_pending` é sempre `false`.

## Países dos nós de um teste em andamento {#node-countries-of-a-running-test}

Para um teste que ainda não terminou, `GET /api/v1/tests/{id}` acrescenta `node_countries` à primeira página (`offset` 0) com o número de nós do teste em cada país, de modo que uma página aberta enquanto o teste está em andamento possa montar as linhas de cada país antes que chegue o primeiro resultado. É apenas um acréscimo. Nenhum campo existente é alterado.

- Cada entrada tem a forma `{"country": "JP", "count": 12}`. O campo `country` é o código de `NodeInfo.country_code` em maiúsculas (`CN` corresponde à China continental, e `HK`, `MO` e `TW` são contabilizados separadamente) e `count` é o número de nós do teste nesse país. As entradas são ordenadas por `count` em ordem decrescente e depois por `country` (uma entrada com país vazio vem primeiro entre as entradas com o mesmo `count`).
- A contagem inclui todos os nós do teste, inclusive os que não confirmaram o recebimento nem responderam (a confirmação de recebimento não é armazenada, por isso não pode ser consultada depois), e a soma das contagens é igual a `summary.node_count`. Uma tarefa reenviada a outro nó (após `node_busy`) é contabilizada no nó ao qual está atribuída no momento da consulta ao teste. Um nó sem país (desativado ou removido, ou cuja localização ainda é desconhecida) é contabilizado com `country` igual a `""`.
- O campo aparece enquanto `summary.finished_at` estiver ausente (o teste está em andamento ou foi interrompido e ainda não foi encerrado) e somente na primeira página. O campo fica ausente em testes concluídos e em todas as páginas com `offset` acima de 0. O fluxo de eventos permanece igual, e a exportação em JSON (`GET /api/v1/tests/{id}/export?format=json`) não inclui `node_countries`.
- O campo não contém IDs nem endereços de nós. Um nó só é identificado nos resultados. Em uma página que exibe uma linha por nó e destino, o número de linhas por país é `count` multiplicado pelo número de destinos distintos em `summary.targets` (um destino informado duas vezes na requisição conta como um só).

## Como adicionar nós por script {#adding-nodes-from-a-script}

Uma chave com o escopo "Gerenciar nós" pode obter tokens de instalação e alterar os seus próprios nós. As demais chaves recebem 403 (`forbidden`)
nessas chamadas. Conceda o escopo apenas às chaves que precisam dele: quem tiver uma dessas chaves pode adicionar nós à sua conta
e ver os endereços públicos dos seus nós.

1. `POST /api/v1/account/node-tokens` retorna um token de instalação (`token`), que funciona uma única vez, até `expires_at`. Ao enviar
   `"accept_rules": true`, você confirma que leu e aceita as [regras dos nós](../nodes/rules).
2. Execute o [instalador](../nodes/install) com o token na máquina. Cada nó precisa do próprio token.
3. `GET /api/v1/account/nodes` lista os seus nós. `PATCH /api/v1/account/nodes/{id}` pausa ou retoma um nó (`paused`) e
   altera os limites (`limits`) ou o distrito dele (`district_geoname_id`). Com este escopo, a lista traz os endereços públicos de cada nó
   (`ipv4`, `ipv6`). Não é possível remover um nó com uma chave: faça isso em Minha conta, com a sessão iniciada.

```sh
curl -fsS -X POST https://www.cloud.me/api/v1/account/node-tokens \
  -H "Authorization: Bearer $CMT_API_KEY" -H "Content-Type: application/json" \
  -d '{"accept_rules": true}'
```

O seu endereço de e-mail precisa estar verificado. Cada conta pode solicitar 10 tokens por hora (acima disso, 429 `rate_limited`) e tem um limite
de nós novos, descrito nas regras dos nós. Ao atingi-lo, a resposta é 409 `node_limit`, com o limite em `details.limit`.

## Erros {#errors}

Os erros incluem `code`, `message_key` e `details`. O site exibe a mensagem no seu idioma. Os programas devem usar `code`.

`busy` (503): a leitura de uma página de uma lista demorou demais e foi interrompida. Tente novamente após `details.retry_after_sec` segundos, valor também enviado em `Retry-After`, ou peça um período mais curto.

Uma alteração está concluída assim que a requisição é respondida, mas um `GET` com chave de API enviado logo em seguida pode chegar a outro centro e mostrar por alguns segundos o estado anterior; nesse caso, envie-o de novo.

Em `invalid_request`, `details.field` indica a entrada. Um parâmetro de consulta é `query.<nome>` quando a validação do esquema ou o intervalo de um parâmetro de data e hora o recusa (`query.limit`, `query.from`), e o próprio nome quando a verificação do servidor recusa um cursor ou outro filtro (`cursor`); um parâmetro de caminho, da mesma forma, `path.<nome>` ou o próprio nome. Quando uma requisição é recusada porque dois parâmetros de data e hora estão na ordem errada, indica o posterior (o gráfico de um monitor com `from` não anterior a `to`: `query.to`). Um campo do corpo da requisição é o caminho dentro do corpo, sem o prefixo `body.` (`expires_at`, `selection.node_ids`, `targets[0]`), e `body` é o corpo inteiro. Datas e horas, em parâmetros e no corpo, vão de `0001-01-01T00:00:00Z` a `9999-12-31T23:59:59Z` (desde a v1.5; fora desse intervalo, `invalid_request` com esse campo).

## Nós ocupados {#busy-nodes}

Cada nó executa até 16 tarefas ao mesmo tempo, ou até 4 no caso de um roteador. O responsável pela hospedagem pode definir um limite menor.

- Ao iniciar um teste, a API retorna `no_nodes_available` (503) se nenhum nó online atender aos critérios e `nodes_busy` (503) se houver nós
  que atendam aos critérios, mas todos estiverem no limite. `details.retry_after_sec` e o cabeçalho `Retry-After` indicam quando tentar novamente.
- As três regiões da central e as execuções dos monitores (quatro emissores ao todo) enviam tarefas de forma independente. Cada emissor só vê as tarefas mais recentes dos demais
  no relatório seguinte do nó, no máximo 25 segundos depois. Se vários emissores lotarem o mesmo nó nesse intervalo, ele
  pode receber até 3 vezes o seu limite em tarefas adicionais. O nó recusa o excedente (`node_busy`). Essas tarefas só são reenviadas quando os operadores ativam esse recurso (desativado por padrão). Nesse caso, em uma seleção aleatória paga em que
  cada nó executa uma única tarefa, uma tarefa recusada é encaminhada uma vez a outro nó que atenda aos critérios e tenha capacidade disponível
  (nunca a um nó que se saiba ser seu), se o prazo da tarefa permitir. Nos demais casos, assim como para os nós especificados ou os seus próprios nós,
  a tarefa é encaminhada mais uma vez ao mesmo nó quando o relatório seguinte desse nó indicar que há capacidade disponível. Uma tarefa é enviada no máximo três vezes ao todo. Só as tarefas que são
  executadas geram cobrança. O resultado de uma tarefa que continuar sendo recusada tem status `rejected` com o código `node_busy`. Essa tarefa não gera cobrança.
- Quando um teste envia a cada nó mais tarefas simultâneas do que ele consegue aceitar (um teste de Prontidão para IPv6 envia até cerca de 16, e um
  roteador aceita 4), a seleção aleatória só escolhe esses nós depois dos que conseguem aceitar todas as tarefas, dentro da cota de cada localidade.
  Um nó com essa limitação, seja escolhido aleatoriamente ou indicado diretamente, executa as tarefas que couberem e também recusa as demais com `node_busy`.

## Alterações {#changes}

As alterações no DNS criptografado são apenas acréscimos. Consulte [Testes de DNS criptografado](#encrypted-dns-tests).
- `POST /api/v1/tests` e os monitores aceitam os tipos `doh`, `dot` e, desde a v1.3, `doq`. `TestSummary.kind` e `NodeResult.kind` podem ter os valores
  `doh`, `dot` ou `doq`.
- `NodeResult.verdict` passa a aceitar `blocked`, `intercepted`, `filtered` e `inconsistent` (antes, o campo só era preenchido em testes
  de Verificação de sequestro), com códigos de motivo em `reasons`. `NodeResult` ganha `answer_digest` e `egress`, e `TestDetail` ganha `encdns`.
- `NodeResult.error_reason` passa a aceitar `dns_malformed`, `doh_status` e `doh_not_dns`.
- Novo endpoint `GET /api/v1/encdns/resolvers`.

O inglês passou a ser o idioma padrão do site e da API.
- Em `GET /api/v1/tests/{id}/export`, o parâmetro `lang` (idioma dos nomes dos nós no CSV) agora tem `en` como valor padrão. Antes, o padrão era
  `zh-CN`. Para obter a saída no idioma anterior, informe `lang=zh-CN`.
- Em `POST /api/v1/auth/register` e `POST /api/v1/auth/oauth/google/start`, o valor padrão de `locale` agora é `en`. Antes, era `zh-CN`.
- Os campos de idioma aceitam `en`, `zh-CN`, `zh-TW`, `ja`, `ko`, `es`, `ru` e `pt-BR`, exatamente com essa grafia.

Seleção de nós por continente
- `continent:AS` agora inclui China continental, Hong Kong, Macau e Taiwan. Um script que envia esse valor também obtém nós
  desses locais. Antes, o valor representava a Ásia sem esses locais (para manter a seleção anterior, especifique os países). Os demais continentes e os aliases `cn`, `hmt` e
  `overseas` mantêm o significado anterior.
- No seletor de nós do site, a escolha é feita por continente, depois por país ou região e, por fim, por província da China continental. O seletor deixou de oferecer
  `cn`, `hmt` e `overseas`.
- Testes de Prontidão para IPv6 sem seleção de nós usam 12 nós distribuídos pelos continentes. São 4 na Ásia (2 na China continental, em redes de
  ISPs diferentes), 3 na Europa, 2 na América do Norte, 1 na América do Sul, 1 na Oceania e 1 na África. Antes, eram 6 na China continental, 2 no conjunto de Hong Kong, Macau e Taiwan
  e 4 nas demais regiões.
- Os monitores salvos com `continent:AS` antes da v1.1 armazenam `continent:AS-legacy` (com os mesmos nós de antes). Uma requisição PUT pode manter esse valor.
- `selection.isps` mantém o comportamento anterior, com `other` indicando um nó sem operadora da China continental (a maioria dos nós fora da China continental).

Informações de BGP (apenas um acréscimo). Consulte [Rede dos endereços de um resultado](#network-of-the-addresses-in-a-result).
- `TestDetail` ganha `bgp` e `bgp_pending`. Nenhum campo existente é alterado.

Países dos nós de um teste em andamento (apenas um acréscimo). Consulte [Países dos nós de um teste em andamento](#node-countries-of-a-running-test).
- Na primeira página de um teste que ainda não terminou, `TestDetail` ganha `node_countries` com o número de nós do teste em cada país. Nenhum campo existente é alterado.
