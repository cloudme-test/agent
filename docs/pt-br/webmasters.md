# Administradores de sites: identificar e bloquear

## Identificar {#identify}

Toda solicitação de teste HTTP do Cloud.me Test inclui o User-Agent abaixo.

```txt
CloudMeTest/<version> (+https://www.cloud.me/bot)
```

O User-Agent informado pelo usuário é apenas acrescentado ao final e nunca substitui esse identificador. As solicitações vêm de
nós hospedados por voluntários e de nós oficiais em vários locais, por isso não há uma lista fixa de IPs.

<!-- api-check: off -->
As solicitações só são enviadas quando um usuário inicia um teste ou quando um monitor configurado por um usuário é executado. Os nós nunca
rastreiam páginas por conta própria nem retornam o conteúdo delas. Os testes HTTP usam apenas GET ou HEAD, seguem no máximo 5 redirecionamentos,
baixam no máximo 2 MB do corpo da resposta e nunca enviam formulários.
<!-- api-check: end -->
<!-- api-check: on -->
As solicitações só são enviadas quando um usuário inicia um teste ou quando um monitor configurado por um usuário é executado. Os nós nunca
rastreiam páginas por conta própria. Os testes HTTP usam apenas GET ou HEAD, seguem no máximo 5 redirecionamentos, baixam no máximo 2 MB do corpo
da resposta, nunca enviam formulários e não retornam o conteúdo das páginas.

Em uma **verificação de API**, um membro pode enviar uma requisição própria, apenas a partir dos nossos nós oficiais. A um domínio que ele não verificou,
só pode enviar GET, HEAD ou OPTIONS sem corpo. Nesse caso, do texto da resposta, só são retornados os valores dos campos JSON que o membro verifica, com no máximo 256 bytes cada.
De um domínio que o membro verificou, também são retornados, se ele pedir, os primeiros 4 KB do texto de cada resposta; eles ficam guardados por 7 dias e só esse membro pode vê-los.
POST, PUT, PATCH e DELETE só vão para um domínio que o membro verificou, com um registro TXT em `_cloudme-test-verify.<domínio>` ou um arquivo
em `/.well-known/cloudme-test-verify.txt`, e só por HTTPS. O User-Agent dessas requisições é sempre o nosso, sem alterações, e elas levam o cabeçalho
`X-CloudMe-Test`, cujo valor é o mesmo em todas as requisições de um teste: se você nos escrever, informe-o e poderemos encontrar o teste. Uma solicitação de exclusão (opt-out) dos testes para um domínio também abrange as verificações de API, mesmo que um membro tenha verificado o domínio.
<!-- api-check: end -->

<!-- assistants: on -->
**Assistentes de IA**: um membro também pode deixar que um assistente de IA inicie testes. Eles são iguais aos demais testes, seguem os mesmos limites, e um pedido de exclusão também vale para eles.
<!-- assistants: end -->

Os testes de DNS criptografado consultam um **resolvedor DNS** indicado pelo usuário, como faria qualquer cliente DNS. Via HTTPS (DoH), cada consulta
inclui o mesmo User-Agent, seja em um `POST` com `application/dns-message`, em um `GET` com `?dns=` ou, para resolvedores com
API JSON, em um `GET` com `?name=` e `?type=`. Cada teste envia no máximo 5 consultas em uma única conexão e nunca segue
redirecionamentos. Assim como Ping, TCPing e traceroute, o DNS sobre TLS (DoT, por TCP) e o DNS sobre QUIC (DoQ, por UDP), na porta 853,
a menos que o usuário indique outra, não enviam User-Agent.

Cada **verificação de TLS** faz no máximo seis handshakes TLS com o servidor (um que oferece as versões TLS 1.0 a 1.3, seguido de um para cada
outra versão) e não envia dados pelas conexões estabelecidas nesses handshakes. Sem STARTTLS, a verificação também envia uma solicitação
`HEAD /` com o User-Agent acima e nunca segue redirecionamentos. As verificações de servidores de e-mail usam STARTTLS e são feitas apenas
pelos nossos nós oficiais. O nó envia `EHLO www.cloud.me` (em IMAP e POP3, envia os comandos de consulta de capacidades e de STARTTLS),
não envia `MAIL FROM` nem `RCPT TO`, não faz login e encerra a conexão logo após o handshake. A porta 25 nunca é usada. Uma solicitação de
exclusão (opt-out) dos testes para um domínio também abrange essas verificações.

## Bloquear {#block}

- **No seu servidor**, recuse solicitações cujo User-Agent contenha `CloudMeTest/`, como no exemplo abaixo para nginx.

  ```nginx
  if ($http_user_agent ~ "CloudMeTest/") { return 403; }
  ```

- **Para solicitar a exclusão (opt-out) dos testes**, comprove que o domínio é seu com um registro TXT no DNS chamado `_cloudme-test.<your domain>` ou com um arquivo em
  `/.well-known/cloudme-test.txt`. Em seguida, envie a solicitação em [Solicitar exclusão (opt-out)](https://www.cloud.me/pt-br/optout). Após a aprovação, o domínio pode ser excluído por completo
  ou ter a frequência dos testes limitada. Para resolvedores, isso também abrange DoT e DoQ, que não enviam User-Agent. A solicitação se aplica aos
  testes de DNS criptografado quando a URL de DoH ou o host de DoT ou DoQ está nesse domínio. Ela também abrange os nomes consultados nos testes. Um
  teste de DNS criptografado não pode consultar nomes sob um domínio excluído.

## Nossos limites {#our-own-limits}

Por padrão, cada alvo recebe no máximo 3.000 tarefas de nós por minuto e 600 simultaneamente, independentemente de quem inicie os testes. O Ping contínuo
tem um limite menor; alguns sites de grande porte e os domínios de teste de provedores de CDN têm limites maiores. Nos testes de DNS criptografado, o alvo é o host do resolvedor.

## Denunciar abuso {#report-abuse}

Se você acredita que alguém está usando o Cloud.me Test para atacar ou assediar seu site, escreva para abuse@cloud.me e informe o alvo, o horário
(com o fuso horário) e o User-Agent das solicitações.
