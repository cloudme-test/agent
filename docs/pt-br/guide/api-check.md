# Verificação de API

Envie uma requisição à sua própria API HTTP a partir dos nossos nós e verifique a resposta: código de status, tempo, cabeçalhos, texto e campos JSON.
Abra a [Verificação de API](https://www.cloud.me/pt-br/api-check); você precisa de uma conta.

Por enquanto, as verificações de API são executadas apenas nos nossos nós oficiais. Os nós da comunidade nunca recebem uma. Elas ainda não podem ser
usadas em monitoramentos, testes em lote nem testes comparativos.

## Para que serve {#use}

- **Funciona em outros lugares?** Sua API responder no seu computador não significa que ela responda em outros locais. Aqui você vê se há resposta de lá também e quanto tempo ela leva.
- **A resposta está certa?** Um código de status 200 diz pouco. Uma verificação olha o conteúdo da resposta, por exemplo se o campo JSON `status` é `ok`.
- **O que os outros recebem depois de uma mudança?** Repita a mesma requisição depois de publicar uma versão, trocar de servidor ou criar uma regra de firewall.

Não é um teste de carga: cada nó envia a requisição uma única vez.

## Sua primeira verificação {#start}

1. Escolha o método e informe o endereço completo, por exemplo `https://api.example.com/v1/orders`.
2. Adicione o que a requisição precisa: cabeçalhos, autenticação (token Bearer, usuário e senha ou um cabeçalho próprio) e, com POST, PUT, PATCH ou DELETE, um corpo.
3. Adicione verificações se não bastar que o código de status esteja entre 200 e 399. Essa condição só vale enquanto você não adicionar nenhuma.
4. Selecione **Teste inicial**. A requisição sai de um só nó.
5. Se a resposta for a esperada, escolha mais nós na página do resultado e envie de novo.

**Colar cURL** preenche o formulário com um comando que você já tem. O comando é lido no seu navegador e não é enviado a lugar nenhum. A página lista o que não
pôde aproveitar: por exemplo, um arquivo (`-d @order.json`), cujo conteúdo você deve colar, ou `-k`, porque os certificados são sempre verificados.

Cada nó substitui estes dois nomes nos parâmetros do endereço, nos valores dos cabeçalhos e no corpo:

| Nome | É substituído por |
|---|---|
| <span v-pre>`{{$uuid}}`</span> | um ID diferente em cada nó, útil por exemplo como chave de idempotência |
| <span v-pre>`{{$timestamp}}`</span> | a hora em segundos |

## Verificações {#checks}

| O quê | Condições |
|---|---|
| Código de status | é um destes códigos ou intervalos, como `200,201` ou `200-299` |
| Tempo total | é de no máximo tantos milissegundos |
| Cabeçalho da resposta | está presente, é igual a, contém |
| Texto da resposta | contém, não contém |
| Campo JSON | está presente, é igual a, é diferente de, contém, é maior que, é menor que |

- Um campo JSON é indicado pelo caminho, como `data.items[0].id`. Uma chave com ponto é escrita `["a.b"]`. Não há curingas.
- O próprio nó avalia a resposta. Ele olha apenas os primeiros 2 MB: se a resposta for maior, a verificação de um campo JSON não é aprovada.
- Um nó é aprovado quando há resposta e todas as verificações são atendidas.

## Como ler o resultado {#result}

| Aparece | O que significa |
|---|---|
| Verificação falhou | O servidor respondeu, mas pelo menos uma verificação não foi atendida. O resultado mostra o que foi recebido |
| Requisição falhou | Não há resposta: o nome não é resolvido, a conexão é recusada ou o certificado não é válido para o host |
| Enviada, sem resposta | A requisição foi enviada por inteiro, mas nada voltou. O servidor pode tê-la executado |
| Não se sabe se foi enviada | O nó não informou nada, então o servidor pode ter recebido a requisição |

Nos dois últimos casos, confira seu servidor antes de enviar a requisição de novo.

Só você pode abrir o resultado. O link não mostra nada a outras pessoas, e o resultado não pode ser compartilhado.

## Requisições que podem alterar dados {#writes}

GET, HEAD e OPTIONS podem ir para qualquer endereço público. POST, PUT, PATCH e DELETE podem alterar algo no servidor, por isso as regras são mais rígidas:

- Elas só vão para um domínio que você verificou ([abaixo](#domains)), e só por HTTPS com um certificado válido para o host.
- Cada nó envia a requisição no máximo uma vez e nunca a repete, nem mesmo depois de um erro. Com 3 nós, sua API a recebe 3 vezes; por isso a página pede confirmação
  quando você escolhe mais de um nó.
- Nenhum redirecionamento é seguido: o redirecionamento é a resposta.
- O User-Agent não pode ser alterado. A requisição também leva o cabeçalho `X-CloudMe-Test`. O valor é o mesmo nas requisições de todos os nós de um teste e aparece na página do resultado, para que você as encontre nos seus logs. Ele não é o ID do teste e não serve para abrir o resultado.

Envie-as apenas a um serviço que você tenha o direito de usar dessa forma e comece com um nó, de preferência em um ambiente de testes.

## Verificar um domínio {#domains}

Abra [Meus domínios](https://www.cloud.me/pt-br/account/domains), adicione o domínio e escolha como comprovar que ele é seu:

| | Registro DNS | Arquivo no site |
|---|---|---|
| Onde | Registro TXT `_cloudme-test-verify.<domínio>` | `https://<host>/.well-known/cloudme-test-verify.txt` |
| Conteúdo | `cmt-verify=<token>` | só o token |
| Abrange | o domínio e todos os nomes abaixo dele | apenas este host, na porta 443 |

A página mostra seu token. Depois, selecione **Verificar**. Um registro DNS novo pode levar alguns minutos para ficar visível.

- Cada conta tem seu próprio token, então várias pessoas podem verificar o mesmo domínio.
- O arquivo precisa estar disponível por HTTPS e sem redirecionamento. Nós o lemos com o User-Agent `CloudMeTest-verify`, de endereços que mudam: o firewall precisa deixá-lo passar.
- Nomes sob os quais qualquer pessoa pode obter um, como `com.cn` ou `github.io`, são recusados. Seu próprio nome abaixo deles é aceito.
- Se o proprietário de um domínio nos pediu [para não testá-lo](../webmasters), ele continua excluído, mesmo que você o tenha verificado.
- O início de uma resposta só pode ser guardado se o domínio estiver verificado, também com GET.

### Mantenha o registro ou o arquivo no lugar {#proof}

Nós o procuramos uma vez por dia.

- **Ele sumiu**: a partir daí, as requisições que podem alterar dados são recusadas. Coloque-o de volta e selecione **Verificar**. Se ele faltar por 3 dias seguidos, o domínio é suspenso e você recebe um e-mail.
- **Não conseguimos saber**, porque seu DNS ou seu site não responde: por ora, nada muda. Mas, para enviar uma requisição que pode alterar dados, precisamos ter visto o registro ou o arquivo nas
  últimas 48 horas. Se faz mais tempo, procuramos de novo naquele momento. Se o encontramos, a requisição sai; se não, ela é recusada, e você tenta outra vez quando seu DNS ou seu site responder. Depois de 7 dias sem uma
  resposta clara, o domínio é suspenso.

Os outros testes do domínio não são afetados.

## Limites {#limits}

| O quê | Limite |
|---|---|
| Pontos | 3 por nó |
| Nós | 1, a menos que você escolha mais, até o número do seu [plano](./limits); no máximo 10 em uma requisição que pode alterar dados |
| Testes que podem alterar dados | 10 por minuto em cada conta |
| Requisições que podem alterar dados | 30 por minuto a um domínio com todos os nomes abaixo dele, somando todas as contas |
| Endereço | 2.048 caracteres |
| Cabeçalhos | 20, com valores de até 1.024 caracteres |
| Corpo | 16 KB |
| Verificações | 10 |
| Tempo limite | De 1 a 30 segundos; 10 se você não alterar |
| Redirecionamentos | Nenhum, a menos que você permita; no máximo 5, só dentro do domínio do endereço e nunca de HTTPS para HTTP |
| Domínios verificados | 20 por conta |

Alguns cabeçalhos não podem ser definidos: `Host`, os relativos à conexão e os que levam a outro host, caminho ou método que não os escolhidos por você.

## O que é guardado e por quanto tempo {#kept}

| O quê | Por quanto tempo |
|---|---|
| O que você envia: caminho e parâmetros do endereço, valores dos cabeçalhos, autenticação, corpo e o que suas verificações procuram | com criptografia, até 24 horas depois do fim do teste |
| O que os servidores respondem: valores dos cabeçalhos, redirecionamentos, valores encontrados pelas verificações e início do texto | com criptografia, 7 dias |
| Todo o resto: método, host, nomes dos cabeçalhos, códigos de status, tempos e o resultado das verificações | como nos seus outros testes |

- O início do texto só é enviado de volta se você ativar **Guardar o início da resposta**: até 4 KB por nó.
- Além disso, uma cópia não criptografada da resposta permanece em uma fila interna por até 24 horas. Os backups criptografados do banco de dados guardam as cópias criptografadas por mais cerca de 5 a 6 semanas.
- Durante 24 horas, você pode repetir o teste sem preencher tudo de novo. Depois disso, é preciso completar o endereço e informar outra vez os valores dos cabeçalhos, a autenticação, o corpo e os valores esperados.
- No resultado, os valores dos cabeçalhos, a autenticação, o corpo e os valores dos parâmetros do endereço aparecem como `***`. Seu navegador também não guarda esses dados, então eles somem quando a página é recarregada.

O melhor é usar uma chave criada para testes, com o mínimo de permissões possível.

## Com a API {#api}

Uma [chave de API](../api/) com a permissão “Executar testes” pode iniciar uma verificação de API. O endereço é o único alvo, e todo o resto vai em `api`:

```sh
curl https://www.cloud.me/api/v1/tests \
  -H "Authorization: Bearer $CMT_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{
    "kind": "api",
    "targets": ["https://api.example.com/v1/health"],
    "api": {
      "method": "GET",
      "checks": [
        {"type": "status", "op": "in", "want": "200"},
        {"type": "json", "name": "status", "op": "eq", "want": "ok"}
      ]
    }
  }'
```

Todos os campos e os motivos de recusa estão na referência: [Iniciar um teste](../api/tests#create-test). Domínios só são verificados no site; com uma chave, você pode
[listá-los](../api/account#list-domains). O que os servidores responderam só é entregue a chaves com a permissão “Executar testes”: uma chave somente leitura
vê os códigos de status, os tempos e o resultado das verificações. Com o cabeçalho `Idempotency-Key`, uma requisição enviada duas vezes por engano inicia um só teste.
