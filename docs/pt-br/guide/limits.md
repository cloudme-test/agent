# Regras de uso e planos

**Pontos** = número de nós × peso do tipo de teste. Nos testes em lote, esse valor também é multiplicado pelo número de alvos. A página mostra o custo antes de você iniciar o teste.
Por exemplo, um teste de DNS criptografado (DoH ou DoT) tem peso 2. Usar 50 nós custa 100 pontos, e testar 3 resolvedores em lote com 50
nós custa 300 pontos.

Há uma cota para a janela de **5 horas** e outra para a janela de **7 dias**. Quando a cota de qualquer uma das janelas se esgota, passam a ser usados créditos de teste (quem fornece nós
ganha esses créditos, conforme as [regras e recompensas](../nodes/rules)). O site mostra o saldo de cada janela e quando ela é reiniciada. Cada resposta da API
inclui `X-Quota-5h-Remaining`, `X-Quota-5h-Reset`, `X-Quota-7d-Remaining`, `X-Quota-7d-Reset`.

Os valores abaixo são iniciais e podem mudar. O site mostra os valores atuais.

| Plano | Cota de 5 horas | Cota de 7 dias | Nós por teste | Nós para traceroute/MTR | Testes simultâneos | Alvos por lote | Monitores / intervalo mínimo / nós por monitor | API | Histórico |
|---|---|---|---|---|---|---|---|---|---|
| Visitante | 200 | 1.000 | 50 | 5 | 1 | sem testes em lote | sem monitores | não | somente por links de compartilhamento, por 30 dias |
| Membro | 1.000 | 6.000 | 200 | 20 | 3 | 20 | 5 / 5 min / 10 | sim | 30 dias |
| Contribuidor de nós | 3.000 | 20.000 | todos | 50 | 5 | 50 | 20 / 1 min / 30 | sim | 90 dias |
| VIP 1 | 2.000 | 12.000 | 500 | 50 | 5 | 50 | 10 / 5 min / 20 | sim | 90 dias |
| VIP 2 | 5.000 | 30.000 | todos | 100 | 10 | 100 | 30 / 1 min / 50 | sim | 180 dias |
| VIP 3 | 10.000 | 60.000 | todos | 100 | 10 | 100 | 100 / 1 min / 100 | sim | 180 dias |

Se você se qualificar para mais de um plano, vale o maior valor de cada item.

**Para proteger os sites testados**, cada alvo pode receber, por padrão, até 3.000 tarefas de nós por minuto e 600 simultaneamente,
independentemente de quem inicia os testes. O Ping contínuo tem um limite menor.
