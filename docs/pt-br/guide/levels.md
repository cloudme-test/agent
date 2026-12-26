# Níveis, medalhas e ranking

Quanto mais seus nós contribuem, maior é seu nível de colaborador. São oito níveis, além de medalhas e de um ranking público da comunidade.
A página [Nível de colaborador](https://www.cloud.me/pt-br/account/level) mostra seu nível, sua pontuação e o próximo passo.

## Os níveis {#levels}

| Nível | Requisito | Recompensa única | Exibição |
|---|---|---|---|
| Nível 1 · Bronze | Um nó aprovado no período de observação e online em pelo menos 90% dos últimos 7 dias | — | Você pode participar do ranking da comunidade |
| Nível 2 · Prata | Pontuação 60 | 500 créditos de teste | — |
| Nível 3 · Ouro | Pontuação 150 | 1.500 créditos de teste | Um link pessoal no ranking |
| Nível 4 · Platina | Pontuação 400 | 4.000 créditos de teste | Seu apelido pode aparecer na página inicial, com prioridade para os níveis mais altos |
| Nível 5 · Diamante | Pontuação 1.000 | 10.000 créditos de teste | Um estilo próprio no ranking |
| Nível 6 · Mestre | Pontuação 2.000 | 20.000 créditos de teste | Seu link no apelido quando ele aparece na página inicial |
| Nível 7 · Grão-mestre | Pontuação 4.000 | 40.000 créditos de teste | Agradecimento na página “Sobre nós” |
| Nível 8 · Lenda | Pontuação 8.000 | 80.000 créditos de teste | Seu apelido no hall da fama, mesmo que seu nível baixe depois |

A cota, os testes e os monitores de cada nível estão nas [regras de uso](./limits).

A recompensa é paga na primeira vez que você alcança um nível, por cada nível que passa, e expira após 180 dias, como os outros créditos de teste.
O que é exibido exige participar do ranking (veja abaixo). Se seu nível baixar, vale o que o nível menor exibe; só o hall da fama permanece.

## Como a pontuação é calculada {#score}

**A pontuação** é a soma do que seus nós contribuíram nos últimos 30 dias. A de um nó são os dias online que contam, divididos por 90% (no máximo 30),
vezes o fator do seu tipo. Por isso, 27 dias online bastam para a pontuação máxima, e reiniciar de vez em quando não faz diferença.

| Tipo de nó | Fator | Pontuação máxima |
|---|---|---|
| Data center | 1 | 30 |
| Banda larga residencial | 1,5 | 45 |
| Rede móvel | 2 | 60 |

Um celular alterna entre Wi-Fi e dados móveis: cada hora conta conforme a rede em que ele estava.

**O que não conta**:

- Horas com confiabilidade abaixo de 80 e horas cujos créditos estão retidos ou foram retirados.
- O período de observação de um nó novo. Quando ele é aprovado, essas horas são somadas.
- A cada dia, mais de 2 nós de data center da mesma rede (número de AS) no mesmo país e mais de 2 nós da mesma sub-rede (IPv4 /24, IPv6 /48).
  Contam os de maior pontuação naquele dia.
- Os dias de um nó cuja sub-rede (IPv4 /24, IPv6 /48) contou para outra conta nos 90 dias anteriores. Se duas contas estão na mesma sub-rede, ela fica com
  a que contou primeiro. Por isso, os nós que você reinstala com outra conta só começam a contar nela depois de 90 dias.
  As redes móveis ficam fora desta regra, porque uma operadora coloca desconhecidos atrás dos mesmos endereços. Um celular no Wi-Fi está na rede desse Wi-Fi.

Um nó que você removeu continua contando pelos dias em que ficou online dentro desses 30 dias. A falta de nós em um lugar e o bônus de IPv6 só influenciam os créditos,
não a pontuação.

A regra sobre outras contas só afeta a pontuação, não os créditos que um nó gera. Se você assumiu o nó de outra pessoa, ou se no seu data center há um nó de um desconhecido na
mesma sub-rede, escreva para nós pela [página de contato](https://www.cloud.me/pt-br/contact) e vamos analisar.

**Subir e descer**: o nível é calculado uma vez por dia (UTC). Assim que sua pontuação alcança a de um nível superior, você sobe na verificação seguinte, até vários níveis de uma vez.
Se ela ficar abaixo da do seu nível, avisamos por e-mail no primeiro dia; após 7 dias seguidos, você desce um nível.

## Medalhas {#medals}

| Medalha | Por que é concedida | Graus |
|---|---|---|
| Constância | Dias seguidos contribuindo | 30 dias · 100 dias · 1 ano · 3 anos |
| Mês perfeito | Meses inteiros online | 1 mês · 3 meses · 12 meses |
| Alcance | Países e regiões com nós | 3 países e regiões · 10 países e regiões · 20 países e regiões · 50 países e regiões |
| Testes realizados | Total de testes feitos para outras pessoas | 10.000 testes · 100.000 testes · 1.000.000 testes · 10.000.000 testes |
| Pioneiro | Locais atendidos onde faltavam nós | 1 local · 3 locais · 10 locais |
| Guia | Pessoas convidadas que cumpriram os requisitos | 1 pessoa · 5 pessoas · 20 pessoas |
| Todas as redes | Nós em data center, banda larga residencial e rede móvel | — |
| Pilha dupla | Um mesmo nó com IPv4 e IPv6 | — |
| Nó de celular | Um nó em um celular | — |
| Primeiro nó | O primeiro nó começou a contribuir | — |
| Colaborador fundador | Um dos primeiros colaboradores de nós | — |
| Colaborador anual | Contribuiu em dias suficientes naquele ano | — |
| Código aberto | Contribuiu para o software de nós de código aberto | — |
| Segurança | Ajudou a tornar o serviço mais seguro | — |

As medalhas são calculadas uma vez por dia, junto com o nível. Você mantém uma medalha mesmo que um nó fique offline ou seja removido; se uma fraude for confirmada, todas são retiradas.

- Um dia conta para os dias seguidos se um dos seus nós ficou online e contou por pelo menos 12 horas. Um dia perdido não quebra a sequência; dois seguidos, sim.
- Um mês conta se um nó ficou online e contou por 99,5% dele (UTC).
- Países, regiões e tipos de rede são os dos últimos 30 dias.
- Os primeiros 100 colaboradores de nós têm um número.
- A medalha anual exige 180 dias de contribuição no ano; em 2026, o primeiro ano, qualquer contribuição basta.
- Os administradores concedem as medalhas de código aberto e de segurança, com um motivo.

## O ranking {#ranking}

A página [Colaboradores da comunidade](https://www.cloud.me/pt-br/thanks) tem três listas: os últimos 30 dias (a mesma pontuação do seu nível), o total e os novos
(os primeiros 90 dias desde a primeira contribuição). Cada uma mostra até 100 colaboradores. Com a mesma pontuação, a posição é a mesma. As listas são atualizadas uma vez por dia.

Enquanto menos de 5 colaboradores participarem, a página os mostra sem posições.

## O que os outros veem {#public}

Nada sobre você é público até que você escolha isso nas [configurações da conta](https://www.cloud.me/pt-br/account/settings):

- **Nada**: seu nome não aparece em lugar nenhum. Só você vê sua posição, na página do seu nível.
- **Apelido e regiões**: a página agradece a você pelo apelido, sem nível, pontuação ou medalhas. A página para quem hospeda nós mostra também os locais dos seus nós, até a cidade.
- **Participar do ranking da comunidade**: apelido, nível, pontuação, posição, medalhas e os locais dos seus nós, até a cidade. Você escolhe até três medalhas para exibir ao lado do apelido.

A partir do nível 3, você pode adicionar um link pessoal (https). Ele aparece depois que um administrador aprova, e só o domínio é exibido.

Seu e-mail, o número da sua conta e os endereços IP nunca são exibidos. Como as duas opções públicas mostram os locais dos seus nós, outras pessoas podem deduzir quais nós da lista pública são seus; se você não quer isso, escolha **Nada**. Você pode sair do ranking quando quiser; a mudança vale em até um minuto.
