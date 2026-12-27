# Privacidade e retenção de dados

Este é um breve resumo de como o Cloud.me Test trata os dados. A política de privacidade e os termos de serviço oficiais
estão disponíveis por meio de links no rodapé do site e prevalecem sobre este resumo.

- **Quem somos** — O Cloud.me Test é operado pela Equipe de Operações do Cloud.me Test, responsável pelos seus dados
  pessoais ("controlador" na terminologia do GDPR).
- **IPs de visitantes** — A limitação da taxa de requisições usa apenas hashes com sal. Os IPs originais ficam no registro de abusos por 7 dias. Os testes que você inicia antes de confirmar seu endereço de e-mail contam para a cota de visitante da sua rede. Por isso, são guardados com a sua conta e com esse hash, pelo mesmo tempo que o teste.
- **Cadastros** — A cada cadastro ou troca de endereço de e-mail, guardamos por 90 dias o horário, o domínio do endereço (nunca o endereço completo), o país, a operadora de rede e o que a verificação automática decidiu, com hashes com sal do endereço IP, da faixa de rede e do endereço de e-mail.
  Quando alguém se cadastra ou troca de endereço de e-mail, podemos consultar o domínio do endereço, nunca o endereço em si, no serviço público de DNS da Cloudflare para saber se ele recebe e-mail.
- **E-mails** — A cada e-mail que alguém nos pede (para se cadastrar, confirmar um endereço ou definir uma senha nova) e a cada aviso sobre uma conta, guardamos por 31 dias o horário, o tipo de e-mail e se ele voltou, com hashes com sal do endereço de e-mail e da faixa de rede de onde veio o pedido. Serve apenas para limitar quantos e-mails podem ser provocados para um mesmo endereço, a partir de uma mesma rede e no total. O endereço em si fica nesses registros só até o e-mail ser enviado, por no máximo um dia.
- **Entrar com o GitHub** — Onde essa opção é oferecida, pedimos ao GitHub apenas permissão para ler seus endereços de e-mail. Guardamos o ID da sua conta do
  GitHub, o endereço principal verificado e o momento em que ela foi vinculada. Na primeira vez, um código enviado a esse endereço confirma que ele é seu; até
  você digitá-lo, o que lemos aguarda por no máximo 30 minutos; cada código que enviamos reinicia esse prazo.
- **Iniciar sessão com a Apple** — Onde essa opção é oferecida, pedimos à Apple apenas seu nome e seu endereço de e-mail. Quando você cria uma conta com a Apple, o nome que você compartilha passa a ser o nome de exibição da conta, que você pode alterar. Guardamos o ID que a Apple nos dá, o
  endereço (o seu ou um oculto, do qual a Apple encaminha os e-mails), se ele é oculto e ainda encaminha e-mails, o momento em que a conta foi vinculada e o do seu último acesso com a Apple, além de um token criptografado que
  só serve para retirar nossa permissão na Apple quando você desvincula a Apple ou exclui sua conta. Se você excluir sua conta Apple e não tiver outra forma de
  entrar, sua conta neste site será excluída após 30 dias, sem exceção.
- **IPs dos nós** — São armazenados na tabela de nós, no histórico de alterações de localização do nó e nos nossos
  registros de verificação, que guardam o endereço que o nó apresenta ao acessar nossos servidores de verificação (o prazo de retenção
  está na tabela da seção "Nós hospedados — o que o agente informa", abaixo). Só o proprietário do nó e os administradores podem ver os endereços do nó.
  O IP do nó nunca é armazenado nos resultados dos testes. Dos dados do nó, os resultados guardam apenas o ID, a localização, o ISP e a carga durante a execução da tarefa.
- **Testes de DNS criptografado** — O resolvedor e o nome consultado são armazenados como parâmetros do teste, assim como o nome consultado em um teste de DNS,
  e são mantidos pelo mesmo prazo que o teste. No modo de recursão completa, nosso servidor DNS autoritativo vê o endereço do resolvedor que consulta
  o nome de uso único de cada nó e o mantém em memória por até 48 horas. Com os resultados, armazenamos apenas a rede (ASN) e a localização
  (país, região e cidade) do resolvedor. Nunca armazenamos o endereço nem a opção EDNS Client Subnet junto com os resultados. Quando o endereço está na rede
  do próprio nó, registramos apenas a marca "oculto". Se a verificação da conexão TLS com o resolvedor falhar (um dispositivo na rede do nó
  pode ter respondido à conexão), guardamos apenas o período de validade dos certificados. Nesse caso, nunca guardamos o assunto, o emissor nem os nomes.
  Dos certificados verificados, removemos os endereços e os nomes que só existem em uma rede local.
<!-- api-check: on -->
- **Verificações de API** — Só você pode abrir os resultados. O que você envia e o que os servidores respondem fica armazenado com criptografia no nosso banco de dados e por pouco tempo (veja a tabela abaixo).
  Além disso, uma cópia não criptografada da resposta permanece em uma fila interna por até 24 horas. Por enquanto, as verificações de API são executadas apenas nos nossos nós oficiais.
<!-- api-check: end -->
- **Exclusão de conta** — O endereço de e-mail e os demais dados pessoais são excluídos. Os testes anteriores são anonimizados,
  e os resultados são mantidos até o fim do prazo normal de retenção.
- **Onde os dados são armazenados** — Em nossos servidores em várias regiões (Ásia, América do Norte e, futuramente, Europa), com replicação entre as regiões.
- **Idade** — Você precisa ter pelo menos 16 anos para criar uma conta. Essa exigência não se aplica aos testes feitos como visitante,
  sem conta. Podemos excluir contas criadas por menores de 16 anos.
- **Cookies** — O próprio site define apenas os cookies a seguir. O `__Host-cmt_session` é o cookie de sessão (válido por até 30
  dias e invalidado quando você sai da conta). O `__Host-cmt_fresh` é definido junto com o cookie de sessão quando
  você entra na conta e renovado sempre que você salva uma alteração ou inicia um teste. Ele guarda apenas o seu horário de expiração e a assinatura correspondente a esta entrada na conta e permite que nossos servidores em
  outra região reconheçam você assim que você entra na conta e mostrem o que você acabou de alterar (válido por 60 segundos e removido quando você sai da
  conta).
  O `__Host-cmt_oauth` é usado para entrar com uma conta externa, como a do Google (válido por 10 minutos).
  O `__Host-cmt_newcomer` é usado, onde o GitHub ou a Apple são oferecidos, enquanto o primeiro acesso por eles espera que você confirme seu endereço ou a criação da conta (um valor aleatório, válido por 30 minutos, que recomeçam a cada código).
  O `__Host-cmt_pk` é usado para entrar com uma chave de acesso quando essa opção é oferecida (um valor aleatório, válido por 10 minutos).
  O `cmt_lang` é o cookie que guarda o idioma que você escolheu no menu de idiomas do site ou da documentação ou, enquanto sua sessão estiver ativa,
  o idioma salvo na sua conta (válido por um ano, pode ser lido por scripts da página e não é usado para outros fins).
  O `cmt_theme` é o cookie que guarda o tema do site salvo na sua conta (Escuro, Claro ou Seguir o sistema)
  para que o site abra com esse tema. Ele é definido quando você entra na conta e quando, com a sessão ativa, abre o
  site ou muda de tema. O cookie é excluído quando não há um tema salvo na sua conta ou quando você exclui sua conta.
  Sair da conta não o exclui. Ele é válido por um ano, pode ser lido por scripts da página e é usado apenas para isso.
  O `cmt_out` é o cookie de saída da conta. Ele guarda apenas a data e a hora da última saída da conta neste navegador, para que um formulário
  preenchido antes disso não apareça de novo. Ele é definido quando você sai da conta, quando exclui sua conta e quando sai de outro dos nossos
  sites em cloud.me e ao mesmo tempo deste, mas não quando a sessão apenas expira (válido por um ano, atualizado na próxima saída da conta,
  enviado apenas para www.cloud.me, pode ser lido por scripts da página e não é usado para outros fins).
  Outros três são comuns aos nossos sites em cloud.me, como o Cloud.me BGP. O `cm_theme` e o `cm_lang` guardam o tema e o idioma que você
  escolheu por último e quando você os escolheu (válidos por um ano, podem ser lidos por scripts da página; enquanto sua sessão estiver ativa,
  uma escolha mais recente também é salva na sua conta). O `cm_auth` indica apenas que este navegador pode ter uma sessão ativa (válido por até
  30 dias, não pode ser lido por scripts da página e é excluído quando você sai da conta). Quando você entra em um desses sites com sua conta ou
  sai dele, o `__Host-cmt_sso` (30 minutos) ou o `__Host-cmt_sso_lo` (10 minutos) guarda um valor aleatório com o qual encontramos sua solicitação.
  A Cloudflare e seu sistema Turnstile de verificação humana podem definir cookies por motivos de segurança, conforme descrito na documentação
  da própria Cloudflare. Nenhum desses cookies é usado para publicidade ou rastreamento entre sites. O site da documentação
  compartilha o tema e o idioma com o site principal, e mudá-los ali muda essa mesma escolha. O tema é guardado no seu navegador e no cookie
  `cm_theme`; o idioma, nos cookies `cmt_lang` e `cm_lang`.
  Ele não define nenhum outro cookie, e suas configurações de busca são guardadas só no seu navegador. Para abrir a documentação no seu idioma,
  nosso servidor lê os cookies `cm_lang` e `cmt_lang` e os idiomas solicitados pelo seu navegador (no cabeçalho `Accept-Language`).

| Dados | Prazo de retenção |
|---|---|
| Contas cujo endereço de e-mail ninguém verifica | 30 dias após o cadastro, a menos que haja um nó, pontos, uma conta externa vinculada ou algo semelhante |
| Testes de visitantes | prazo definido para visitantes, de até 180 dias |
| Testes de membros | conforme o nível do membro, até 180 dias |
| O que você envia em uma verificação de API | com criptografia, até 24 horas depois do fim do teste | <!-- api-check: on -->
| O que os servidores respondem a uma verificação de API, inclusive o início do texto, se você pedir | com criptografia, 7 dias | <!-- api-check: on -->
| Cópias criptografadas de ambos nos backups criptografados do banco de dados | por mais cerca de 5 a 6 semanas | <!-- api-check: on -->
| Domínios que você verifica | até você removê-los ou excluir sua conta; os suspensos por um administrador, até você excluir sua conta | <!-- api-check: on -->
| Resultados brutos de monitoramento | 30 dias |
| Resumos de monitoramento em intervalos de 5 minutos e de 1 hora | 13 meses |
| Dados de integridade dos nós e resultados de verificação | 90 dias |
| Casos de fraude e relatórios de análise de nós | 2 anos após o encerramento do caso (recursos e reincidência) |
| Estatísticas de disponibilidade e de ganhos dos nós | 40 dias |
| Latência do nó ao gateway | 30 dias |
| Deduções de pontos | 1 ano |
| Livro-razão de créditos de teste | 2 anos (sem afetar os saldos) |
| Lotes de créditos e totais iniciais necessários para calcular o saldo | enquanto a conta existir. São anulados quando a conta é excluída e apagados 2 anos depois |
| Registros de recompensas | 2 anos (registros financeiros, assim como o livro-razão de créditos) |
| Vínculos de indicação | enquanto a conta existir e por 2 anos após sua exclusão |
| Estatísticas de demanda (um hash com sal do IP para visitantes e o ID da conta para membros) | 35 dias |
| ID de uma conta externa desvinculada, como a do Google (para impedir que ela seja vinculada novamente de forma automática) | até você vinculá-la novamente ou excluir sua conta |
| Logs dos servidores (com IDs de contas e endereços de e-mail mascarados) | com rotação, geralmente por alguns dias |
| Conexões de assistentes de IA (nome, tipo, permissões, hash da chave, datas) | até 90 dias após o término | <!-- assistants: on -->
| Chamadas de assistentes de IA (horário, ferramenta, resultado, pontos e número do teste; não o que foi perguntado) | 30 dias | <!-- assistants: on -->
| Backups do banco de dados | cerca de 5 a 6 semanas |

## Nós hospedados — o que o agente informa {#hosted-nodes-what-the-agent-reports}

O agente informa apenas os dados necessários para realizar medições e agendar tarefas (os campos são definidos no [protocolo do agente](./protocol)).

- **Registro inicial** — O token de instalação de uso único, a chave pública que o próprio nó gerou, a versão do agente,
  a plataforma (Linux, um contêiner, OpenWrt, Merlin, Android), o sistema operacional e a arquitetura da CPU. A partir daí, o nó se <!-- macos: off -->
  a plataforma (Linux, macOS, um contêiner, OpenWrt, Merlin, Android), o sistema operacional e a arquitetura da CPU. A partir daí, o nó se <!-- macos: on -->
  autentica com a própria chave e o token deixa de ser usado.
- **A cada conexão com um gateway e a cada sondagem de latência** — O ID do nó, a versão do agente, a plataforma, o sistema operacional,
  a arquitetura, o canal de atualização, o modelo da CPU ou da placa (obtido de `/proc/cpuinfo`, que em placas ARM normalmente informa o modelo da placa), <!-- macos: off -->
  a arquitetura, o canal de atualização, o modelo da CPU ou da placa (obtido de `/proc/cpuinfo`, que em placas ARM normalmente informa o modelo da placa; em um Mac, o nome do chip), <!-- macos: on -->
  a memória total e os testes que o nó pode executar. A cada conexão, também são listados os resultados cuja entrega ainda não foi confirmada
  e a atualização malsucedida mais recente (versões e motivo). A partir da versão 1.5, o agente também informa as
  impressões digitais (informações públicas) das chaves públicas de lançamento que aceita para verificar a assinatura
  de uma atualização, e os nós instalados a partir de um pacote OpenWrt informam a versão desse pacote.
  Um agente em contêiner também informa qual mecanismo de contêiner o executa e se ele roda sem root.
- **Sinal de atividade a cada 25 segundos** — A carga média de 1 minuto, a memória em uso, o número de tarefas em execução, o tamanho dos resultados que aguardam
  envio, há quanto tempo o agente está em execução, o tráfego consumido hoje e neste mês e qual limite o impede de aceitar tarefas no momento.
  A carga e a memória correspondem à máquina inteira. Em um contêiner Docker, geralmente correspondem à máquina hospedeira.
  Ao iniciar e depois cerca de uma vez por hora, o agente (a partir da versão 1.2) mede o próprio desempenho. A medição dura algumas centenas
  de milissegundos e ocorre de preferência quando o agente está ocioso, com a etapa de processamento na CPU em baixa prioridade (em um Mac, em prioridade normal). Os resultados seguem com o próximo sinal de atividade.
  O agente informa o número de CPUs e quanto tempo de CPU o cliente gasta em um handshake TLS 1.3 (troca de chaves X25519MLKEM768, verificação de uma assinatura ECDSA P-256
  e verificação de uma cadeia de dois certificados RSA-2048), além do tempo de CPU gasto na análise de um cabeçalho de resposta HTTP. Também informa quanto tempo
  uma tarefa em espera leva para perceber a chegada dos dados (a mediana e os percentis 90 e 99 do atraso de escalonamento, e a proporção de atrasos acima de 1 ms), em quanto uma pausa de 1 ms ultrapassa o tempo solicitado e a carga durante o teste.
  No início de cada conexão, após cada mudança e cerca de uma vez por hora, o agente (a partir da versão 2.4.0) também informa o estado dos servidores DNS que o nó usa.
  Para cada um, informa a posição na lista, se está na própria máquina, em uma rede privada ou em uma rede pública, se responde, quantas consultas recebeu na última hora
  e quantas ficaram sem resposta, e a mediana do tempo de resposta. Não envia os endereços desses servidores nem os nomes consultados.
- **Cada resultado de teste** — A medição em si e a carga média de 1 minuto ao fim da tarefa.
  A partir da versão 2.4.0, os resultados também informam quanto tempo o nó esperou pelos próprios servidores DNS e, em um teste de DNS
  com o resolvedor do próprio nó, qual servidor da lista respondeu quando não foi o primeiro. Eles não contêm o endereço desses servidores.
<!-- macos: on -->
- **Em um Mac** com [`--real-line`](./nodes/macos#real-line) ativado — Se o nó ficou offline porque não podia usar a conexão do próprio Mac, ele informa o motivo em uma palavra
  (por exemplo, `blocked`) na conexão seguinte e, com isso, que a opção está ativada. Não informa a conexão nem a VPN, e não armazenamos esse dado.
<!-- macos: end -->
- **O que os gateways observam diretamente** — O endereço IP público do nó quando ele se conecta e em cada sondagem de latência, e o tempo de ida e volta até o nó (uma vez
  logo após iniciar e depois aproximadamente a cada 6 horas, o nó inicia com cada gateway uma breve sondagem de latência assinada que não transporta dados de medição).

O agente não informa o nome de host da máquina nem os endereços MAC de suas interfaces de rede. Ele usa os endereços da rede local
apenas no próprio nó para recusar testes cujo alvo seja a rede local do nó. Antes de armazenar ou encaminhar um resultado,
os servidores também removem as informações que ele revela sobre a rede do próprio nó. O endereço IPv4 público do nó e seu prefixo IPv6 /64
são substituídos por `[node]`. O primeiro salto do traceroute (o roteador do proprietário do nó) e os saltos com endereços não públicos
ficam sem endereço no resultado. Nos testes de DNS enviados ao resolvedor do sistema, o endereço do resolvedor é substituído por `system`.
Em um teste de recursão completa, o endereço de saída do resolvedor é ocultado se coincidir com o IPv4 público do nó ou pertencer ao prefixo IPv6 /64 do nó.

Assim como qualquer servidor com o qual o nó se comunica, o alvo de um teste vê o endereço IP público do nó. Em um teste de DNS criptografado,
o alvo é o operador do resolvedor, que também vê o nome consultado, como ocorre com qualquer cliente DNS. O nó nunca envia credenciais ao
resolvedor, pois testes com endereços de resolvedores que contêm um ID de conta ou um token (no caminho ou na string de consulta de uma URL DoH,
ou em um nome de host DoH ou DoT) são executados apenas em nós oficiais.

Em um Mac, quando o macOS informa que o nome do destino de um teste não existe, o nó consulta mais uma vez, sem criptografia, o servidor DNS da rede, e esse servidor vê o nome ([detalhes](./nodes/macos#tests)). Ele nunca faz isso com os nomes que você mesmo consulta. Com [`--real-line`](./nodes/macos#real-line) ativado, o nó consulta assim, sem criptografia, todos os nomes, mesmo com um DNS criptografado configurado no macOS: esse servidor vê os nomes dos destinos dos testes e dos nossos próprios servidores. <!-- macos: on -->

Com `--real-line` ativado, um Mac também abre duas vezes uma página do endereço dos nossos gateways (`agent.cloud.me/cdn-cgi/trace`), uma pela própria conexão e outra pelo caminho habitual, para descobrir se a opção faz diferença: depois de se conectar, depois que a conexão muda e, em seguida, a cada hora, nunca mais de uma vez por hora. Quando nenhum gateway responde, ele tenta uma conexão criptografada com o nosso site (`www.cloud.me`), sem enviar nenhuma solicitação, pela própria conexão e, se falhar, pelo caminho habitual, cerca de uma vez por minuto. Com uma VPN ligada, nossos servidores veem também o endereço da VPN, como em qualquer visita. A solicitação da página informa o agente e sua versão, mas não contém ID do nó, token nem cookies. O próprio Mac compara os dois endereços, não os armazena e não os informa. <!-- macos: on -->

**O que é público** — Qualquer pessoa com o link de um resultado de teste pode ver, para cada nó que executou o teste, o ID, o país ou a região,
a cidade, o ISP, o ASN, o tipo de rede (data center, banda larga residencial ou rede móvel), os testes que o nó pode executar e a carga média de 1 minuto ao fim da tarefa
(`load1`). Se o nó já tiver medido o próprio desempenho, também é possível ver quanto tempo o processamento do próprio nó pode ter acrescentado a cada resultado.
A estimativa, calculada com base no autoteste do nó e nessa carga, é apresentada em `overhead` como um total e seus componentes (o tempo de CPU do handshake
TLS, o tempo de CPU da análise da resposta e o atraso de escalonamento). Esses valores determinam duas marcas. A marca `weak_cpu` aparece quando
a estimativa é de pelo menos 5 ms e corresponde a pelo menos 10% do tempo principal do resultado. No traceroute e no MTR, que não têm um tempo principal,
basta que a estimativa seja de pelo menos 5 ms. A marca `high_load` aparece quando a carga é igual ou superior ao número de CPUs do nó. Para um nó que ainda
não fez o autoteste, a marca aparece com carga de 2 ou mais em roteadores e de 8 ou mais nos demais nós. A lista de nós e a página de distribuição de nós
exibem as mesmas informações de localização, ISP e status online. O número de CPUs não é exibido diretamente. A marca `high_load` e a estimativa
podem revelá-lo. Quando o nó não está ocupado, os componentes da estimativa são os tempos medidos no autoteste (com resolução de 0,1 ms).
Os modelos da CPU e da placa, a memória, o tráfego, os tempos de atividade e os endereços IP dos nós nunca são exibidos.

| Dados do nó | Prazo de retenção |
|---|---|
| Endereços do nó (IPv4 e IPv6 públicos) | enquanto o nó existir. Os dados são apagados com a exclusão do nó ou da conta |
| Informações sobre o dispositivo do nó — plataforma, sistema operacional, arquitetura, modelo da CPU ou da placa, memória total, versão do agente, versão do pacote, canal de atualização, recursos disponíveis, chaves públicas de lançamento aceitas pelo nó, atualização malsucedida mais recente, autoteste mais recente (mantemos apenas o último, e a fila entre os gateways e nosso banco de dados também mantém cada autoteste por até 24 horas), o momento em que ele foi realizado e os limites que você definiu | enquanto o nó existir. Os dados são apagados com a exclusão do nó ou da conta |
| Histórico de alterações de localização do nó, com o novo endereço IP público, o anterior e a localização obtida a partir do IP | 90 dias. A entrada mais recente de cada nó é mantida junto com o nó. A exclusão do nó ou da conta apaga os endereços do histórico |
| Endereço apresentado pelo nó ao acessar nossos servidores de verificação, armazenado nos registros de verificação | 90 dias. O endereço é apagado com a exclusão do nó ou da conta |
| Qual faixa de rede (IPv4 /24 ou IPv6 /48, exceto em redes móveis) contou para o nível de colaborador em cada dia e para quem: um hash com sal da faixa e outro que representa a conta, sem endereço IP nem ID da conta | 90 dias, também depois da exclusão do nó ou da conta, porque uma faixa conta para uma única conta em 90 dias |
| Dados mantidos após a exclusão de um nó, como ID, proprietário, chave pública, localização, ISP e datas e horários de criação e exclusão | junto com o registro do nó, para manter registros financeiros, analisar recursos e prevenir abusos |
| Status registrado a cada minuto — se o nó está online ou offline, a carga média de 1 minuto, a memória em uso, o número de tarefas em execução, a latência até o gateway e o tempo de execução do programa do nó desde a última inicialização (usado para detectar ciclos de reinicialização após uma atualização) | 90 dias |
| Demais valores do sinal de atividade — tamanho dos resultados que aguardam envio, contadores de tráfego e limite em vigor | sem armazenamento persistente. Apenas os valores mais recentes ficam em memória e são descartados cerca de 90 segundos depois que o nó fica offline |
| Carga nos resultados dos testes e, a partir da versão 1.2, estimativa da parcela de tempo atribuível ao processamento do próprio nó, calculada quando o resultado é armazenado, com as marcas correspondentes | junto com o resultado do teste (até 180 dias, com prazo de 30 dias para resultados brutos de monitoramento). A exclusão do nó não apaga esses dados |
| Latência do nó ao gateway (o menor tempo de ida e volta de cada dia) | 30 dias |

## Usuários no Espaço Econômico Europeu (GDPR) {#users-in-the-european-economic-area-gdpr}

O serviço está disponível para usuários no EEE, e o GDPR se aplica ao tratamento dos dados pessoais desses usuários.

- A política de privacidade estabelece a finalidade e a base legal de cada tipo de tratamento (execução do nosso acordo com você,
  nossos interesses legítimos, seu consentimento ou o cumprimento de uma obrigação legal), bem como os prazos de retenção dos dados.
- Você pode acessar, corrigir e apagar seus dados pessoais, restringir o tratamento desses dados ou se opor a ele, obter uma cópia
  dos seus dados e revogar seu consentimento a qualquer momento. Para exercer esses direitos, escreva para privacy@cloud.me. Respondemos em até um mês.
  Você também pode apresentar uma reclamação à autoridade supervisora de proteção de dados da sua região.
- Cloudflare, Google (Google Workspace) e Resend tratam dados em nosso nome de acordo com seus respectivos acordos de tratamento de dados
  e os transferem para fora do EEE com base nas cláusulas contratuais padrão da UE.
- Não designamos um representante na UE, nos termos do artigo 27(2) do GDPR, pois o tratamento é ocasional, em pequena escala,
  de baixo risco e não envolve categorias especiais de dados. Reavaliaremos essa decisão se o número de usuários na Europa crescer
  significativamente ou quando nosso data center na Europa entrar em operação.

## Lei aplicável {#governing-law}

Os termos de serviço são regidos pelas leis da Região Administrativa Especial de Hong Kong, e os tribunais de Hong Kong
têm jurisdição. Isso não afeta os direitos que a legislação do local onde você mora lhe garante como consumidor.

Envie solicitações de acesso, correção ou exclusão de dados pessoais e quaisquer outras solicitações relacionadas à privacidade para privacy@cloud.me.
