# Regras e recompensas

## O que o nó executa {#what-runs}

O nó executa testes de velocidade do site, Ping, TCPing, DNS, DNS criptografado (DoH, DoT, DoQ), verificações de TLS, traceroute, MTR e outros semelhantes para
alvos escolhidos pelos usuários. Você pode limitar o tráfego, os horários de funcionamento e os tipos de teste na área Minha conta. **Para ganhar créditos
e obter aprovação automática, permita testes de HTTP, DNS e TCPing**. Um nó que bloqueia qualquer um desses tipos não ganha créditos e
só pode ser aprovado manualmente.

Os tipos de teste se dividem em três categorias.

- **Padrão** — executado em todos os nós cujos responsáveis pela hospedagem não restringiram os tipos de teste. Seu nó começa a executar um novo tipo padrão assim que
  passa a usar uma versão do agente que inclua esse tipo. Se você marcou tipos específicos, o nó segue exatamente essa seleção, e um novo tipo
  fica desativado até que você o marque. Marcar todos os tipos equivale a não impor restrições.
- **Mediante ativação** — tipos mais exigentes (que geram mais tráfego ou custos maiores para você), executados em um nó da comunidade somente se o responsável pela hospedagem os marcar.
  Ainda não há nenhum.
<!-- api-check: off -->
- **Somente em nós oficiais** — tipos que nunca são executados em nós da comunidade. Ainda não há nenhum. Tarefas que precisam ser executadas nos nossos próprios nós por causa dos seus
  parâmetros, como requisições com credenciais, são encaminhadas individualmente a esses nós.
<!-- api-check: end -->
<!-- api-check: on -->
- **Somente em nós oficiais** — tipos que nunca são executados em nós da comunidade. Por enquanto, só a [verificação de API](../guide/api-check). Outras tarefas que precisam ser executadas nos nossos próprios nós por causa dos seus
  parâmetros, como requisições com credenciais, são encaminhadas individualmente a esses nós.
<!-- api-check: end -->

DNS criptografado (DoH, DoT e DoQ) é um tipo padrão. A partir da versão 1.2.0 do agente (DoQ, a partir da 1.3.0 e só em servidores), seu nó o executa, a menos que você tenha restringido os tipos de teste.
Para desativá-lo, desmarque DoH, DoT e DoQ em "Meus nós", na área Minha conta (ou, nas configurações locais do nó, liste os
tipos permitidos em `CMT_ALLOWED_KINDS` sem incluir `doh`, `dot` nem `doq`). Esse tipo não é obrigatório para ganhar créditos e
obter aprovação automática.

A verificação de TLS também é um tipo padrão. A partir da versão 1.3.0 do agente, seu nó a executa, a menos que você tenha restringido os tipos de teste (para desativá-la, desmarque esse tipo
ou deixe `tls` fora de `CMT_ALLOWED_KINDS`). Cada tarefa realiza no máximo seis handshakes TLS com o servidor indicado pelo usuário. A variante
STARTTLS, que se comunica com servidores de e-mail, é executada apenas nos nossos nós oficiais e nunca no seu.

## Adesão e fase experimental {#trial}

- Nas verificações automáticas, o sistema identifica o tipo de rede (de data center, residencial ou móvel) e verifica se a saída para a internet usa VPNs ou proxies (nesses casos, os testes não medem a
  rede local). Saídas suspeitas passam por análise manual. O sistema aplica o limite de um nó por IPv4 público (exceto endereços IP de redes móveis, veja abaixo), com contagem por /64 no IPv6, e verifica o relógio e os recursos do nó.
  Em um Mac, o nó pode [não passar pela VPN](./macos#real-line).
- Na fase experimental de 1 hora (contada a partir da primeira vez que o nó fica online), o nó só executa tarefas de comparação, cujos resultados não são exibidos aos
  usuários. Esses resultados são comparados com os de nós confiáveis nas proximidades enquanto o sistema avalia a disponibilidade, a taxa de sucesso, a precisão do relógio e os resultados das verificações.
  Em seguida, o sistema analisa automaticamente o desempenho do nó.
  - **Aprovado** — o nó entra em operação e começa seu período de observação (veja abaixo).
  - **Ainda não há resultados suficientes** — o nó continua coletando resultados, e o sistema volta a avaliá-lo em intervalos de alguns minutos, por até 6 horas
    a partir do início da tentativa atual. Se, ao fim desse prazo, os resultados ainda forem insuficientes, um administrador fará a análise.
  - **Há algo a corrigir** — a disponibilidade do nó foi baixa demais, muitos testes falharam ou o relógio está fora de sincronia. O nó
    repete a fase experimental (até 3 tentativas no total), e enviamos um e-mail com os ajustes necessários. Mantenha o nó conectado, garanta que os testes possam
    ser concluídos com sucesso (use uma conexão estável e verifique se nenhum firewall ou filtro bloqueia o tráfego de saída de HTTP, DNS, TCPing e Ping) e mantenha o
    relógio sincronizado (ative o NTP). A nova tentativa começa na próxima conexão do nó, de modo que o tempo offline não consome tentativas. Se a
    última tentativa também falhar, um administrador analisa o nó.
  - **Rejeitado** — a rejeição ocorre em caso de resultados fabricados, localização fisicamente impossível ou um segundo nó seu no mesmo bloco IPv6
    /64 (instalação duplicada). O nó é suspenso. Você pode apresentar um recurso na área Minha conta.
  - **Análise manual** — aplica-se aos casos pouco claros, como resultados que parecem suspeitos sem evidências conclusivas, e aos casos sujeitos aos limites abaixo.
- Durante o período de observação (atualmente, de pelo menos 1 hora), um nó que entrou em operação automaticamente executa tarefas reais e ganha créditos sob condições específicas.
  - O nó recebe mais tarefas de verificação do que os outros nós.
  - Os créditos ganhos durante a observação ficam retidos e são liberados no fim do período. Para encerrar a observação, é preciso completar esse tempo e conferir um número suficiente de
    tarefas de verificação (atualmente, 30), o que costuma levar cerca de 8 horas no total. Se o nosso sistema de verificação ficar temporariamente indisponível, os créditos continuam retidos até que ele
    volte a funcionar e verifique o nó. Até lá, o nó não é selecionado para testes que indiquem uma província, um ISP ou um
    nó específico.
  - O nó só executa tarefas de HTTP, DNS, TCPing e Ping e não é usado para verificar outros nós. Os testes de HTTP, DNS e TCPing precisam
    continuar permitidos até o fim do período, pois a verificação depende deles; você pode pausar o nó a qualquer momento.
- Quando são detectados resultados fabricados durante a observação, o nó é suspenso e perde os créditos retidos (os créditos são devolvidos se o
  recurso for deferido). Se for detectada uma localização fisicamente impossível (o que também pode ocorrer por erro na base de dados de geolocalização de IP),
  o nó é suspenso e seus créditos continuam retidos até que haja uma decisão sobre um recurso ou que um administrador decida o caso.

## Limites de novos nós {#limits}

- A contagem de novos nós por conta inclui os nós em fase experimental, os que aguardam análise sem nunca terem entrado em operação e os que estão em observação, além dos
  tokens de instalação ainda não usados. O limite é de 10 por vez e passa a 20 quando um dos seus nós conclui o período de observação (ou é
  aprovado por um administrador) e a conta não tem nenhum caso de fraude. Nos 30 dias seguintes à rejeição de um dos seus nós por
  resultados fabricados ou localização impossível, à reprovação de um deles no período de observação ou à abertura de um caso de fraude contra a conta, o
  limite é de 1. Nesse intervalo, um novo nó que for aprovado na fase experimental ainda será encaminhado para análise manual.
- Quando muitos nós de um mesmo local entram em operação automaticamente, os próximos passam por análise manual. Atualmente, isso acontece após a entrada em operação automática de 2 nós do mesmo
  bloco IPv4 /24 (/48 para nós que usam apenas IPv6) em um intervalo de 7 dias ou de 10 nós de uma mesma rede de data center (ASN) em um intervalo de um dia.

Os valores desta seção e da anterior estão em vigor e podem mudar.

## Nós em celulares Android {#android-phone-nodes}

Um celular Android com acesso root pode funcionar como nó (veja como [instalar um nó](./install)) e
contribuir com medições de redes móveis. Esses nós também seguem as regras abaixo.

- **O fator depende da rede do endereço IP, como nos demais nós**. O tipo de nó (data center, banda larga
  residencial ou rede móvel) depende apenas da categoria da rede (ASN) à qual pertence o endereço IP usado
  pelo celular para se conectar. O fator é de 1× para data center, 1,5× para banda larga residencial e 2×
  para rede móvel. O filtro "Rede móvel" usa o mesmo tipo. A rede informada pelo celular (dados móveis ou
  Wi-Fi) e o uso de um emulador não influenciam o cálculo dos créditos nem a seleção de nós. A rede
  informada aparece como observação em "Meus nós", na área Minha conta. Se o celular passar para outra rede
  (por exemplo, da banda larga residencial para os dados móveis), o tipo do nó passa a seguir o novo
  endereço IP.
- O nome do nó de um celular indica o local e o tipo "Celular", sem incluir a operadora. Quando a rede ou a
  operadora muda, o nó mantém o mesmo nome e número. A operadora atual aparece separadamente nas informações
  do nó.
- Por padrão, o módulo só executa o nó com dados móveis e interrompe a execução quando o celular se conecta
  ao Wi-Fi. Defina `ONLY_CELLULAR=0` no arquivo `module.conf` do módulo para que o nó funcione em qualquer
  rede.
- Nós de proprietários diferentes podem compartilhar um endereço **IPv4 público** quando ele pertence a uma
  rede móvel (as operadoras usam um mesmo endereço para muitos dispositivos). Isso vale tanto para nós de
  celular quanto para nós de outras plataformas. Em redes de banda larga residencial, de data center ou sem
  classificação, vale o limite de um nó por IPv4. Nós do mesmo proprietário não podem compartilhar um
  endereço em nenhuma rede. Os créditos continuam a ser distribuídos por bloco IPv4 /24, como nos demais
  nós.
- Se a rede do celular for de um data center (o ASN pertence a essa classe), o nó é reprovado
  automaticamente na fase experimental (`platform_mismatch`). Se o celular passar para uma rede assim depois
  de o nó entrar em operação, inclusive por uma VPN, o nó é encaminhado para análise. Os nós da comunidade
  não podem ser executados no Android para x86_64 (amd64), usado em emuladores.
- Fora esse caso, depois que o nó entra em operação, se o celular mudar de local, o nó só é encaminhado para análise quando
  o novo endereço IP corresponder a outro local segundo as regras de precificação (outra província na China
  continental ou, nos demais lugares, outra divisão administrativa de primeiro nível ou outra cidade,
  conforme o critério local de precificação dos nós) ou a outro país. Uma troca de operadora, de rede (ASN)
  ou de cidade dentro do mesmo local não conta como mudança de local. As informações sobre a operadora e a
  rede do nó são atualizadas de acordo com a rede usada na conexão, e o local exibido permanece o mesmo.
- O limite padrão de tráfego é de 2 GB por mês. Você pode alterá-lo em "Meus nós", até o máximo de 30 GB.
  Por padrão, não há limite diário.

## Verificação {#verification}

O sistema envia tarefas de verificação de tempos em tempos, com mais frequência durante a fase experimental e o período de observação. Os nós não conseguem
distingui-las das tarefas normais. Após a fase experimental, uma parte das tarefas reais também é executada por nós confiáveis nas proximidades para comparação.
Penalidades automáticas exigem evidências claras (por exemplo, conteúdo HTTPS alterado). Os demais casos são analisados por uma pessoa. Se a
pontuação de confiabilidade de um nó cair demais, ele é pausado e passa por uma nova fase experimental depois de se recuperar.

## Suas obrigações ao hospedar um nó {#your-duties-as-a-host}

Ao hospedar um nó, você aceita os termos de serviço do site. As obrigações de quem hospeda um nó estão resumidas abaixo.

- As tarefas que seu nó recebe e os respectivos dados de teste (os alvos e parâmetros das tarefas, o conteúdo das requisições e as medições) só podem ser usados para
  executar essas tarefas. **Não divulgue esse material** (publicando, repassando ou guardando cópias e compartilhando-as) e **não
  o adultere** (mudando a forma como o nó faz as medições, falsificando resultados ou modificando-os).
- Se você descumprir essas obrigações, perde a permissão para hospedar nós (seus nós são desativados ou sua conta é suspensa). Se nossas
  verificações confirmarem fraude, os créditos correspondentes também são retirados (todos os créditos ganhos desde 30 dias antes da abertura do
  caso, conforme os termos de serviço).

## Recompensas {#rewards}

Tarefas concluídas rendem créditos de teste, que você pode usar quando sua cota se esgotar. Quem contribui e atende aos critérios
recebe o plano "Colaborador de nós" (consulte as [regras de uso](../guide/limits)). Os créditos são registrados a cada hora como pendentes e ficam disponíveis automaticamente
após 48 horas se a verificação for bem-sucedida nesse intervalo (os créditos que um novo nó ganha durante o período de observação são liberados quando esse período
termina). Os créditos expiram 180 dias após a liberação, a começar pelos mais antigos. O cálculo e os valores
atuais estão em [Como são calculados](#rates). Os testes que você inicia e os testes em que seu próprio nó é selecionado pelo nome não rendem créditos.

### Como são calculados {#rates}

- Por tarefa concluída: pontos × escassez × fator do tipo de nó × confiabilidade ÷ 100.
- Por hora on-line, também um valor-base: valor-base × escassez × fator do tipo de nó.

| Item | Valor atual |
|---|---|
| Pontos | o que o teste custa por nó para quem o inicia (veja as [regras de uso](../guide/limits)) |
| Escassez | de 0,5 a 5; é calculada a cada hora pela oferta e pela demanda e é maior onde faltam nós. Os valores de todos os lugares estão no [mapa de nós](https://www.cloud.me/pt-br/nodes#gaps) |
| Data center | 1 |
| Banda larga residencial | 1,5 |
| Rede móvel | 2 |
| Um nó com IPv6 | soma 0,1 ao fator do seu tipo |
| Valor-base por hora on-line | 0,5 |
| Horas com confiabilidade abaixo de 60 | não rendem créditos |
| Mais de 2 nós no mesmo bloco IPv4 /24 ou IPv6 /48 | dividem o que 2 nós ganhariam |

Esses valores podem mudar.

## Privacidade {#privacy}

Só você e os administradores podem ver o endereço IP do seu nó: ele aparece em "Meus nós", em Minha conta, e na API com uma chave sua que tenha o escopo
"Gerenciar nós". Ninguém mais o vê, nem no site, nem na API, nem nos links de compartilhamento.

Quando seu nó aceita apenas alguns tipos de teste, a lista pública de nós (no site e pela API, sempre sem endereços IP) mostra os tipos que você marcou na área Minha conta. Durante o período de observação, são exibidos apenas HTTP, DNS, TCPing e Ping.

Seu nó não testa endereços da sua LAN. O traceroute e o MTR marcam como ocultos os saltos do seu lado da rede. Quando
uma consulta DNS feita pelo resolvedor do próprio nó recebe uma resposta que aponta para a sua rede (um endereço privado, um endereço de loopback,
0.0.0.0, outro endereço da sua rede ou um nome local como .lan ou .local), a resposta é omitida e apenas marcada
como oculta.
Há duas situações em que informações continuam visíveis. A consulta a um nome interno com sufixo público (como db.example.com) ainda retorna seus registros TXT,
e é possível saber se esse nome existe internamente. Se o seu roteador responder por conta própria a todas as consultas destinadas à porta 53, é ele que responde às consultas ao resolvedor escolhido pelo
usuário, e essas respostas não são verificadas.

Como qualquer servidor com que seu nó se comunica, o alvo de um teste vê o endereço IP público do seu nó. Em um teste de DNS criptografado,
o alvo é o operador do resolvedor, que também vê o nome consultado, como ocorre com qualquer cliente DNS. No trajeto pela rede, só o
nome do servidor (SNI) fica visível. Seu nó nunca envia credenciais a um resolvedor (endereços de resolvedores privados, com um
ID de conta ou um token na URL do DoH ou no nome do host, só são testados em nós oficiais), e suas requisições DoH incluem o
User-Agent `CloudMeTest/`. Nos testes de recursão completa, a origem das consultas do resolvedor é indicada apenas pela rede e pela
localização. Quando as consultas saem da sua própria rede (de um resolvedor que você opera), a origem não é exibida. Se a conexão TLS com um resolvedor
não passar na verificação (por exemplo, porque um proxy TLS na sua rede respondeu), o resultado mostra apenas o motivo da falha, o hash da chave e o
período de validade do certificado, sem jamais exibir o titular, o emissor ou os nomes do certificado.
