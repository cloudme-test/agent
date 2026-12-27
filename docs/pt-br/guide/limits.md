---
aside: false
pageClass: cmt-wide
---
# Regras de uso e planos

**Pontos** = número de nós × peso do tipo de teste. Nos testes em lote, esse valor também é multiplicado pelo número de alvos. A página mostra o número de nós e o custo antes de você iniciar o teste.
Por exemplo, um teste de DNS criptografado (DoH, DoT ou DoQ) tem peso 2. Usar 50 nós custa 100 pontos, e testar 3 resolvedores em lote com 50
nós custa 300 pontos.

## Cota {#quota}

Há uma cota para a janela de **5 horas** e outra para a janela de **7 dias**. Quando a cota de qualquer uma das janelas se esgota, passam a ser usados créditos de teste (quem fornece nós
ganha esses créditos, conforme as [regras e recompensas](../nodes/rules)). O site mostra o saldo de cada janela e quando ela é reiniciada. Cada resposta da API
inclui `X-Quota-5h-Remaining`, `X-Quota-5h-Reset`, `X-Quota-7d-Remaining`, `X-Quota-7d-Reset`.

## Limites de cada plano {#plans}

Os valores abaixo são iniciais e podem mudar. `GET /api/v1/usage` retorna os que se aplicam a você: seus limites (`limits`) e os pontos que cada
tipo de teste custa por nó e alvo (`points`).

| Plano | Cota de 5 horas | Cota de 7 dias | Nós por teste | Nós para traceroute/MTR | Testes simultâneos | Alvos por lote | Monitores / intervalo mínimo / nós por monitor | API | Histórico |
|---|---|---|---|---|---|---|---|---|---|
| Visitante | 200 | 1.000 | 50 | 5 | 1 | sem testes em lote | sem monitores | não | somente por links de compartilhamento, por 30 dias |
| Membro | 1.000 | 6.000 | 200 | 20 | 3 | 20 | 5 / 5 min / 10 | sim | 30 dias |
| Colaborador de nós, nível 1 (Bronze) | 3.000 | 20.000 | todos | 50 | 5 | 50 | 20 / 1 min / 30 | sim | 90 dias |
| Colaborador de nós, nível 2 (Prata) | 4.000 | 27.000 | todos | 50 | 6 | 50 | 30 / 1 min / 30 | sim | 90 dias |
| Colaborador de nós, nível 3 (Ouro) | 6.000 | 40.000 | todos | 100 | 8 | 100 | 50 / 1 min / 50 | sim | 180 dias |
| Colaborador de nós, nível 4 (Platina) | 8.000 | 55.000 | todos | 100 | 10 | 100 | 80 / 1 min / 80 | sim | 180 dias |
| Colaborador de nós, nível 5 (Diamante) | 12.000 | 80.000 | todos | 100 | 15 | 100 | 150 / 1 min / 100 | sim | 180 dias |
| Colaborador de nós, nível 6 (Mestre) | 16.000 | 110.000 | todos | 100 | 20 | 100 | 200 / 1 min / 100 | sim | 180 dias |
| Colaborador de nós, nível 7 (Grão-mestre) | 24.000 | 160.000 | todos | 100 | 25 | 100 | 250 / 1 min / 100 | sim | 180 dias |
| Colaborador de nós, nível 8 (Lenda) | 40.000 | 250.000 | todos | 100 | 30 | 100 | 300 / 1 min / 100 | sim | 180 dias |
| VIP 1 | 2.000 | 12.000 | 500 | 50 | 5 | 50 | 10 / 5 min / 20 | sim | 90 dias |
| VIP 2 | 5.000 | 30.000 | todos | 100 | 10 | 100 | 30 / 1 min / 50 | sim | 180 dias |
| VIP 3 | 10.000 | 60.000 | todos | 100 | 10 | 100 | 100 / 1 min / 100 | sim | 180 dias |

Se você se qualificar para mais de um plano, vale o maior valor de cada item.
Como os colaboradores de nós alcançam cada nível está na página [Níveis, medalhas e ranking](./levels).

**Até você confirmar seu endereço de e-mail**, sua conta testa com a cota de visitante do endereço de rede: 200 pontos em 5 horas e um teste por
vez, compartilhados com todos que usam esse endereço sem conta ou com uma conta não confirmada, e com a verificação humana antes de cada teste. Mesmo assim, os testes
aparecem no seu histórico. Chaves de API, assistentes de IA, verificações de API, monitores e hospedagem de nós exigem um endereço confirmado. Sua cota de membro vale <!-- api-check: on -->
aparecem no seu histórico. Chaves de API, assistentes de IA, monitores e hospedagem de nós exigem um endereço confirmado. Sua cota de membro vale <!-- api-check: off -->
a partir do primeiro teste depois da confirmação.

**Algumas contas novas começam com uma cota reduzida**, por exemplo quando muitas contas são criadas com um mesmo domínio de e-mail ou a partir de uma mesma rede em
pouco tempo. Uma conta assim tem uma cota própria, do tamanho da de um visitante: 200 pontos em 5 horas, um teste por vez e 30 hosts diferentes por hora, sem a
verificação humana. Ela pode hospedar um nó novo, mas ainda não pode criar chaves de API, assistentes de IA, monitores nem canais de notificação. "Minha conta"
mostra até quando; vincular uma conta do Google com endereço do Gmail encerra isso na hora. Com um endereço de e-mail descartável, a cota continua reduzida até você trocar o endereço ou
vincular uma conta do Google desse tipo.

**Para proteger os sites testados**, cada alvo pode receber, por padrão, até 3.000 tarefas de nós por minuto e 600 simultaneamente,
independentemente de quem inicia os testes. O Ping contínuo tem um limite menor.

**Hosts e portas diferentes**: em uma hora, um membro pode testar até 200 hosts diferentes (400 nos planos com lotes de 100
alvos), e um visitante até 30. Em qualquer plano, é possível testar no máximo 10 portas diferentes do mesmo host. `www.example.com` e `example.com` contam como um único
host, um host testado várias vezes na mesma hora conta uma vez, e os monitores não contam. Um teste acima do limite não é iniciado;
a mensagem informa a partir de quando ele pode ser feito.

<!-- api-check: on -->
**Verificações de API**: 3 pontos por nó. Uma requisição que pode alterar dados sai de no máximo 10 nós e tem limites próprios (veja [Verificação de API](./api-check#limits)).
<!-- api-check: end -->
