# Administradores de sites: identificar e bloquear

## Identificar {#identify}

Toda solicitação de teste HTTP do Cloud.me Test inclui o User-Agent abaixo.

    CloudMeTest/<version> (+https://www.cloud.me/bot)

O User-Agent informado pelo usuário é apenas acrescentado ao final e nunca substitui esse identificador. As solicitações vêm de
nós hospedados por voluntários e de nós oficiais em vários locais, por isso não há uma lista fixa de IPs.

Os testes de DNS criptografado consultam um **resolvedor DNS** indicado pelo usuário, como faria qualquer cliente DNS. Via HTTPS (DoH), cada consulta
inclui o mesmo User-Agent, seja em um `POST` com `application/dns-message`, em um `GET` com `?dns=` ou, para resolvedores com
API JSON, em um `GET` com `?name=` e `?type=`. Cada teste envia no máximo 5 consultas em uma única conexão e nunca segue
redirecionamentos. Assim como Ping, TCPing e traceroute, o DNS sobre TLS (DoT, na porta 853, a menos que o usuário indique outra)
não envia User-Agent.

Cada **verificação de TLS** faz no máximo seis handshakes TLS com o servidor (um que oferece as versões TLS 1.0 a 1.3, seguido de um para cada
outra versão) e não envia dados pelas conexões estabelecidas nesses handshakes. Sem STARTTLS, a verificação também envia uma solicitação
`HEAD /` com o User-Agent acima e nunca segue redirecionamentos. As verificações de servidores de e-mail usam STARTTLS e são feitas apenas
pelos nossos nós oficiais. O nó envia `EHLO www.cloud.me` (em IMAP e POP3, envia os comandos de consulta de capacidades e de STARTTLS),
não envia `MAIL FROM` nem `RCPT TO`, não faz login e encerra a conexão logo após o handshake. A porta 25 nunca é usada. Uma solicitação de
exclusão (opt-out) dos testes para um domínio também abrange essas verificações.

## Bloquear {#block}

- **No seu servidor**, recuse solicitações cujo User-Agent contenha `CloudMeTest/`, como no exemplo abaixo para nginx.

      if ($http_user_agent ~ "CloudMeTest/") { return 403; }

- **Para solicitar a exclusão (opt-out) dos testes**, comprove que o domínio é seu com um registro TXT no DNS chamado `_cloudme-test.<your domain>` ou com um arquivo em
  `/.well-known/cloudme-test.txt`. Em seguida, envie a solicitação em Minha conta. Após a aprovação, o domínio pode ser excluído por completo
  ou ter a frequência dos testes limitada. Para resolvedores, isso também abrange DoT, que não envia User-Agent. A solicitação se aplica aos
  testes de DNS criptografado quando a URL de DoH ou o host de DoT está nesse domínio. Ela também abrange os nomes consultados nos testes. Um
  teste de DNS criptografado não pode consultar nomes sob um domínio excluído.

## Nossos limites {#our-own-limits}

Por padrão, cada alvo recebe no máximo 3.000 tarefas de nós por minuto e 600 simultaneamente, independentemente de quem inicie os testes. O Ping contínuo
tem um limite menor. Nos testes de DNS criptografado, o alvo é o host do resolvedor.

## Denunciar abuso {#report-abuse}

Se você acredita que alguém está usando o Cloud.me Test para atacar ou assediar seu site, escreva para abuse@cloud.me e informe o alvo, o horário
(com o fuso horário) e o User-Agent das solicitações.
