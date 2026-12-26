---
pageClass: cmt-faq
---
# Perguntas frequentes

## Por que alguns nós exibem "tempo limite excedido"? {#timeout}

Eles não responderam dentro do prazo (tempo limite por nó + 15 segundos). Não há cobrança pelos nós que excedem esse prazo.

## Por que os IPs dos nós ficam ocultos? {#addresses}

Para proteger os voluntários que operam os nós. Os resultados mostram apenas a região, a rede e o tipo de rede.

## Os testes são indexados por mecanismos de busca? {#search-engines}

Não. As páginas de resultados incluem `noindex` e só podem ser abertas pelos respectivos links.

## Como faço para testar IPv6? {#ipv6}

PING, traceroute e MTR usam IPv4 por padrão. Selecione IPv6 nos parâmetros ou use a ferramenta "IPv6".

## Minha cota acabou. {#quota}

Aguarde o reinício da janela ou use créditos de teste. Você ganha créditos ao operar um nó.

## A API exige verificação em duas etapas? {#two-step}

Não. Crie até 5 chaves de API em Minha conta. Você pode restringi-las por escopo e IP de origem.

## Qual é a diferença entre DoH, DoT e DoQ? {#doh-dot-doq}

Os três transportam consultas DNS comuns de forma criptografada, de modo que as redes intermediárias
não conseguem lê-las nem alterá-las sem que a mudança seja detectada. O DoT (DNS sobre TLS) tem uma porta própria, a 853, o que facilita a identificação e o bloqueio do protocolo pelas redes.
O DoH (DNS sobre HTTPS) envia as consultas como solicitações HTTPS, geralmente pela porta 443, junto com o tráfego da web.
O DoQ (DNS sobre QUIC) também usa a porta 853, mas sobre UDP: conecta com menos idas e voltas, e um pacote perdido não atrasa as outras consultas. Testar os três mostra
em quais locais cada um funciona.

## Por que um teste de DNS criptografado mostra uma primeira consulta e outras que reutilizam a conexão? {#first-query}

A primeira consulta inclui a abertura da
conexão e o handshake TLS. Esse é o tempo que uma consulta leva para um cliente que precisa se conectar primeiro. As demais consultas usam
a conexão já aberta e mostram o tempo por consulta quando o cliente mantém essa conexão.

## O que significam "Suspeita de bloqueio", "Suspeita de interceptação" e "Filtrado pelo resolvedor"? {#verdicts}

"Suspeita de bloqueio" indica que o resolvedor está inacessível a partir da
rede desse nó, embora outros nós tenham conseguido acessá-lo. "Suspeita de interceptação" indica que algo entre o nó e o resolvedor respondeu à
conexão TLS com outro certificado. "Filtrado pelo resolvedor" indica que o próprio resolvedor reteve ou alterou a resposta de acordo com
sua política.
Veja [DNS criptografado](./guide/tools#encrypted-dns).

## O que é recursão completa? {#recursion}

Cada nó consulta um nome de domínio de uso único, o que impede que a resposta venha do cache. Assim, você mede todo o processo de consulta do
resolvedor e vê de onde partem as consultas dele, com indicação apenas da rede e do local.

## Não quero que meu site seja testado. {#opt-out}

Consulte [Administradores de sites](./webmasters).
