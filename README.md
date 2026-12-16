# Backend da Casa de Bigodes

API Go para contas, sessões e sincronização do progresso. O banco é PostgreSQL no Supabase; a autenticação e as regras HTTP ficam nesta API. O navegador não recebe credenciais do banco.

## Configuração local

1. Copie `.env.example` para `.env` e configure `DATABASE_URL` com a connection string PostgreSQL do Supabase, incluindo `sslmode=require`.
2. Configure `APP_ORIGIN=http://localhost:5173` e `SERVER_ADDR=:8080`.
3. Inicie a API a partir da pasta `backend` ou use `npm run dev:api` na raiz. O servidor carrega `.env` da pasta atual; variáveis já definidas no processo têm prioridade. Você também pode apontar outro arquivo com `DOTENV_PATH`.

```powershell
cd backend
$env:DATABASE_URL="postgresql://..."
go run ./cmd/server
```

A API inicializa as tabelas com `backend/internal/store/schema.sql` e oferece `GET /healthz`.

## Deploy no Render com Docker

O `render.yaml` na raiz cria um Web Service Docker usando `backend/Dockerfile`. Conecte o repositório ao Render e use **Blueprint** para importar essa configuração. O serviço usa a porta `PORT` fornecida pelo Render e verifica a saúde em `/healthz`.

No painel do serviço, preencha `DATABASE_URL` com a connection string PostgreSQL do Supabase (`sslmode=require`). `APP_ORIGIN`, `COOKIE_SECURE` e `COOKIE_SAME_SITE` já estão configurados no Blueprint para `https://meow.farigab.com`. Se o front-end estiver em outro domínio, atualize `APP_ORIGIN` para a origem exata dele.

Depois do deploy, configure `VITE_API_BASE_URL=https://<nome-do-servico>.onrender.com/api` nas variáveis de ambiente do build do front-end e publique o front-end novamente. Isso evita que o navegador tente conectar a API em `localhost`.

Para login Google, configure também `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` e `GOOGLE_REDIRECT_URL=https://<nome-do-servico>.onrender.com/api/auth/google/callback` no serviço Render e cadastre o mesmo callback no Google Cloud. O domínio gerado pelo Render pode ser consultado na página do serviço.

## Login por e-mail e Google

Cadastro nativo exige senha com pelo menos 12 caracteres. As senhas são derivadas com Argon2id; cookies de sessão são opacos, `HttpOnly` e armazenados no banco somente como SHA-256. A sessão expira após 30 dias. O backend aplica limite básico por IP às tentativas de cadastro e login.

O Google OAuth usa Authorization Code, `state`, `nonce` e validação da assinatura RS256 e das claims do ID token. Cadastre no Google Cloud o callback que corresponde exatamente a `GOOGLE_REDIRECT_URL`, depois configure `GOOGLE_CLIENT_ID` e `GOOGLE_CLIENT_SECRET`. A integração Google permanece desativada enquanto essas variáveis estiverem vazias. Para exibir a opção no front-end, defina `VITE_GOOGLE_AUTH_ENABLED=true` antes de iniciar o Vite.

Em produção, configure `APP_ORIGIN` com a origem exata do front-end, `COOKIE_SECURE=true` e HTTPS. Se front-end e API estiverem em sites diferentes, use `COOKIE_SAME_SITE=none` junto com `COOKIE_SECURE=true`.

## API

- `POST /api/auth/register` e `POST /api/auth/login`: `{ "email": "...", "password": "..." }`
- `POST /api/auth/logout`, `GET /api/auth/me`
- `GET /api/auth/google/start`: inicia o redirecionamento OAuth
- `GET /api/game/save`: obtém o save e a revisão atual
- `POST /api/game/save/initialize`: cria no servidor o save inicial de uma conta sem progresso
- `POST /api/game/save/migrate`: importa uma única vez um save local normalizado para a versão 11. Contas existentes no início da migração recebem essa permissão; contas novas não.
- `POST /api/game/save/upgrade`: atualiza um save antigo da nuvem, preservando saldo, ciclo e horário processado
- `POST /api/game/actions`: `{ "action": { ... }, "revision": 3 }`; o servidor aplica a ação às regras e devolve o estado e a revisão canônicos
- `POST /api/game/advance`: processa ciclos, recompensas, cenas e visitantes no servidor
- `PUT /api/game/save`: desativado; snapshots enviados pelo navegador não são aceitos como atualização
- `POST /api/guest/session`: inicia ou retoma o progresso convidado, identificado por cookie `HttpOnly`; aceita `legacyState` apenas na primeira criação para importar um save local existente
- `POST /api/guest/actions` e `POST /api/guest/advance`: atualizam o progresso convidado no servidor com controle de revisão
- `POST /api/guest/claim` (autenticado): vincula o progresso convidado a uma conta sem save. Se a conta já tiver progresso, o save da conta prevalece e o convidado é descartado

Os saves convidados expiram após 90 dias sem atividade. A importação local da primeira sessão é um caminho de compatibilidade e não pode provar que o saldo antigo foi legítimo; depois da criação, as ações e recompensas são validadas pelo servidor.
- `POST /api/dots/rooms` cria uma sala autenticada; `POST /api/dots/rooms/{code}/join` entra com o código, `GET /api/dots/rooms/{code}` sincroniza o tabuleiro e `POST /api/dots/rooms/{code}/moves` registra uma linha. As partidas são para duas contas e o servidor valida turno, linhas e quadrados.

O primeiro save de uma conta existente pode ser importado uma vez. Como saves locais antigos não têm histórico verificável, o saldo dessa importação é tratado como legado. Depois dela, ações e avanços de tempo são calculados no backend; o navegador mantém o save apenas como cache.

O cadastro por senha entra imediatamente e ainda não envia confirmação, redefinição ou recuperação por e-mail. Também não há fluxo para vincular Google a uma conta nativa já existente: por segurança, não se juntam contas apenas porque os e-mails coincidem.

## Presentes para contas existentes

Publique o backend (ele aplica o schema ao iniciar) e o frontend. Aguarde o carregamento da nova versão pelos jogadores. No console SQL do PostgreSQL, com a conta proprietária da função, execute uma vez por campanha.

```sql
SELECT gift_online('mimo-de-dezembro-2026', 2000);
```

O resultado é o número de contas creditadas. O valor padrão é 2000. Use outro código para cada nova distribuição. Repetir o código não duplica o presente: credita apenas contas elegíveis que ainda não o receberam, mantendo a data e o valor originais da campanha. Isso também permite atualizar uma campanha já disparada para alcançar quem estava offline. O crédito é imediato; o aviso aparece quando a pessoa voltar ao jogo. O histórico fica em coin_campaigns e coin_gifts.

Entram contas criadas antes do início do dia da campanha, no fuso horário do banco, que já tenham um progresso v11 válido. Contas criadas no próprio dia ou depois ficam de fora. Convidados ficam de fora. Para testar, execute internal/store/gifts_test.sql apenas em um banco de teste vazio com o schema aplicado.

## Recuperação de senha

Configure `RESEND_API_KEY` e `RESEND_FROM` no ambiente do serviço de API. Para testes, use `RESEND_FROM=onboarding@resend.dev`; em produção, verifique seu domínio no Resend e use um remetente desse domínio. `APP_ORIGIN` deve apontar para o domínio do jogo. Sem SMTP configurado, o endpoint responde de forma genérica, mas não envia e-mail.

O fluxo usa links de uso único que expiram em 30 minutos. A senha nova precisa ter pelo menos 12 caracteres e todas as sessões antigas são encerradas.
