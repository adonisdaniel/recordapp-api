# RecordApp API

Backend en **Go** para RecordApp: gestiona usuarios, categorías, recordatorios y sus actividades, programa los avisos y los envía por **Telegram** hasta que cada actividad se marca como realizada (o se agota el límite de reavisos). Usa **Turso (libSQL)** en producción y SQLite local para desarrollo.

El frontend (web + Telegram Mini App) vive en un repositorio separado: `recordapp-web`.

## Cómo funciona

- **Categoría → Recordatorio → Actividades.** Un recordatorio define título, descripción, categoría, fecha de inicio, duración en días, una o varias horas por día y su política de reavisos. Al crearlo se generan todas sus actividades (por ejemplo, 09:00 y 21:00 durante 5 días = 10 actividades).
- Cada actividad es independiente: al llegar su hora el bot envía el primer aviso; si no se marca como hecha, envía hasta `max_nudges` reavisos cada `nudge_interval_minutes`.
- Los reavisos se omiten dentro de las horas de silencio del usuario (el aviso inicial siempre se envía). Cuando empieza la siguiente actividad de un recordatorio, se cancelan los reavisos pendientes de la anterior; la anterior queda como atrasada y se puede completar igualmente.
- Marcar como hecho funciona desde Telegram (botón **✅ Hecho**) o desde la app; en ambos casos se cancelan los avisos pendientes de esa actividad.
- Al editar fecha, duración, horarios, zona horaria o reavisos se conservan las actividades ya hechas y se recalculan las pendientes.
- El scheduler es un bucle dentro del mismo binario que la API. Reclama trabajos en la base de datos con un lease, por lo que no se duplican envíos entre ejecuciones normales. La entrega es *al menos una vez*: un fallo justo después de enviar y antes de registrar el resultado podría repetir un mensaje.
- En hosts que duermen instancias (Render Free), un schedule de **QStash** llama cada 5 minutos a `POST /internal/tick` con firma HMAC. El tick mantiene la instancia despierta y ejecuta el scheduler al despertar; el bucle interno sigue procesando cada 20 segundos mientras está activa. Ver [Render Free + QStash](#render-free--qstash-latido-externo).
- Los trabajos con error `429` se reprograman respetando `retry_after`; los errores temporales usan espera exponencial; un `403` o un chat inexistente marca la conexión de Telegram como `needs_attention` y la app pide reconectar.

## Stack

- Go 1.26 (el `go.mod` lo indica; Go descarga la toolchain automáticamente si tu versión local es anterior).
- Router `chi`, `database/sql`.
- Driver oficial `libsql-client-go` para Turso y `modernc.org/sqlite` (Go puro, sin CGO) para SQLite local.
- Cliente HTTP propio para la Bot API de Telegram.
- Migraciones SQL embebidas y aplicadas automáticamente al arrancar.
- Sin Redis ni cola externa: la tabla `notification_jobs` actúa como outbox.

## Estructura

```text
cmd/api/              binario principal (API + webhook + scheduler)
cmd/botsetup/         registra webhook, comandos y botón Mini App en Telegram
internal/bot/         manejo de /start, /app y callbacks de botones
internal/config/      carga y validación de variables de entorno
internal/database/    apertura SQLite/Turso, migraciones embebidas
internal/dotenv/      carga opcional de .env en local (sin pisar variables exportadas)
internal/domain/      modelos, validaciones, generación de actividades y horas de silencio
internal/httpapi/     rutas REST, CORS, auth, rate limit, webhook y /internal/tick
internal/notify/      interfaz Channel + adaptador Telegram (base para WhatsApp u otros)
internal/qstash/      verificación de la firma JWT de QStash para /internal/tick
internal/scheduler/   reclamación y envío de avisos
internal/service/     reglas de negocio y transacciones
internal/store/       consultas SQL
internal/telegram/    cliente Bot API, validación de Login Widget/Mini App y mensajes
```

## Inicio rápido local

Requisitos: Go 1.24+ (con descarga automática de toolchain) y, opcionalmente, un bot de Telegram.

```bash
cp .env.example .env
# Para desarrollo local el archivo ya trae DEV_AUTH=true y SQLite en ./data/recordapp.db
go run ./cmd/api
```

El binario carga automáticamente `.env` si existe (funciona igual en bash, zsh y fish) y **no sobrescribe** variables que ya hayas exportado en la terminal. `cmd/botsetup` hace lo mismo.

La API queda en `http://localhost:8080`. Comprueba con:

```bash
curl http://localhost:8080/healthz
# {"status":"ok"}
```

Con `DEV_AUTH=true` puedes iniciar sesión sin Telegram (el frontend muestra el botón «Entrar en modo desarrollo»):

```bash
curl -s -X POST http://localhost:8080/api/auth/dev \
  -H 'Content-Type: application/json' -d '{}'
```

> `DEV_AUTH` nunca debe estar activo en producción: la configuración falla al arrancar si `APP_ENV=production` y `DEV_AUTH=true`. El login de desarrollo no vincula Telegram ni envía mensajes reales.

Para trabajar con el frontend en local, este usa por defecto el proxy de Vite (`/api` → `http://localhost:8080`).

## Variables de entorno

| Variable | Obligatoria | Descripción |
|---|---|---|
| `APP_ENV` | No | `development` (por defecto) o `production` (logs JSON, sin auth dev). |
| `PORT` | No | Puerto HTTP, por defecto `8080`. |
| `TURSO_DATABASE_URL` / `DATABASE_URL` | No | `libsql://…` para Turso, `https://…`/`http://…` para un servidor libSQL, o `file:./data/recordapp.db` en local. |
| `TURSO_AUTH_TOKEN` | Con Turso | Token de Turso. |
| `TELEGRAM_BOT_TOKEN` | Para el bot | Token de @BotFather. Sin él no hay webhook ni scheduler. |
| `TELEGRAM_BOT_USERNAME` | Para vincular | Nombre del bot sin `@`; se usa para generar el deep link `t.me/<bot>?start=connect_…`. |
| `TELEGRAM_WEBHOOK_SECRET` | Con bot | Secreto que Telegram envía en `X-Telegram-Bot-Api-Secret-Token`. Genéralo con `openssl rand -hex 32`. |
| `TELEGRAM_WEBHOOK_URL` | Solo `botsetup` | URL pública HTTPS del webhook: `https://api.tudominio.com/webhooks/telegram`. |
| `TELEGRAM_API_BASE_URL` | No | Solo pruebas; por defecto `https://api.telegram.org`. |
| `WEBAPP_URL` | Recomendada | URL pública del frontend. Se usa en los botones «Abrir RecordApp». Para Mini App debe ser HTTPS. |
| `PUBLIC_API_URL` | Con QStash | URL pública del backend sin barra final, p. ej. `https://recordapp-api.onrender.com`. Se valida contra el `sub` de la firma de QStash. En producción debe ser HTTPS. |
| `QSTASH_CURRENT_SIGNING_KEY` | No | Clave actual de firma de QStash. Si está definida, se habilita `POST /internal/tick`. |
| `QSTASH_NEXT_SIGNING_KEY` | No | Clave siguiente para rotar las claves de QStash sin cortar el tick. |
| `CORS_ORIGINS` | Sí en producción | Orígenes del frontend separados por coma, p. ej. `https://app.tudominio.com`. |
| `SESSION_TTL_HOURS` | No | Duración de sesión; por defecto `720` (30 días). |
| `DEV_AUTH` | No | `true` habilita `/api/auth/dev`; solo desarrollo. |
| `SCHEDULER_ENABLED` | No | Por defecto `true` si hay `TELEGRAM_BOT_TOKEN`; `false` lo desactiva (no se envían avisos nuevos). |
| `SCHEDULER_INTERVAL_SECONDS` | No | Frecuencia de sondeo; por defecto `20`. |
| `SCHEDULER_BATCH` | No | Trabajos máximos por ciclo; por defecto `20`. |

## Configurar Telegram

1. Crea un bot con [@BotFather](https://t.me/BotFather) (`/newbot`) y anota el token y el username. Usa bots distintos para desarrollo y producción.
2. Define en el backend `TELEGRAM_BOT_TOKEN`, `TELEGRAM_BOT_USERNAME`, `TELEGRAM_WEBHOOK_SECRET`, `TELEGRAM_WEBHOOK_URL` y `WEBAPP_URL`.
3. Despliega la API en una URL HTTPS pública (Fly.io, Railway, Render, VPS con Docker, etc.).
4. Registra el webhook, los comandos y el botón de menú Mini App:

   ```bash
   go run ./cmd/botsetup
   ```

   Esto llama a `setWebhook` (con `allowed_updates: message, callback_query`), `setMyCommands` (`/start`, `/app`) y `setChatMenuButton` con `WEBAPP_URL` si es HTTPS.
5. Para el **Login Widget** en navegador, configura el dominio del frontend en BotFather con `/setdomain`. El backend valida la firma HMAC con el token del bot.
6. Flujo de vinculación:
   - Desde la web: el usuario inicia sesión con el Login Widget y pulsa **Conectar Telegram**. La app pide un enlace de un solo uso (`POST /api/telegram/link`), abre el bot y, al pulsar **Iniciar**, el webhook consume el token y guarda el chat privado.
   - Desde la Mini App: el backend valida `initData`, crea la sesión y vincula automáticamente el chat privado del usuario.
   - Cada usuario solo recibe avisos en su propio chat privado. Los callbacks de botones verifican que la actividad pertenezca a quien pulsa.

## Base de datos: Turso en producción

```bash
turso db create recordapp
turso db show recordapp --url
turso db tokens create recordapp
```

Configura `TURSO_DATABASE_URL=libsql://…` y `TURSO_AUTH_TOKEN=…`. Las migraciones de `internal/database/migrations` se aplican solas al arrancar. Para desarrollo local no necesitas Turso: `DATABASE_URL=file:./data/recordapp.db` usa SQLite con WAL y foreign keys.

Tablas principales: `users`, `categories`, `reminder_plans`, `plan_times`, `occurrences`, `notification_jobs`, `channel_connections`, `sessions`, `link_tokens`.

## API REST

Todas las rutas bajo `/api` (salvo `/api/config` y las de autenticación) requieren `Authorization: Bearer <token>`. Los errores tienen la forma `{"error":"mensaje"}`.

| Método | Ruta | Descripción |
|---|---|---|
| GET | `/healthz` | Salud del servicio (incluye ping a la base). |
| GET | `/api/config` | Configuración pública: bot, URL de la app y si el auth dev está activo. |
| POST | `/api/auth/telegram/widget` | Login web con los datos firmados del Login Widget. |
| POST | `/api/auth/telegram/webapp` | Login de Mini App con `init_data`; vincula el chat. |
| POST | `/api/auth/dev` | Login de desarrollo (solo con `DEV_AUTH=true`). |
| POST | `/api/auth/logout` | Revoca la sesión actual. |
| GET / PATCH | `/api/me` | Perfil, conexión de Telegram y ajustes (`timezone`, `quiet_start`, `quiet_end`). |
| POST | `/api/telegram/link` | Genera un deep link de un solo uso para vincular el chat. |
| GET / POST | `/api/categories` | Lista (con contadores) y crea categorías. |
| PATCH / DELETE | `/api/categories/{id}` | Edita o elimina (409 si tiene recordatorios). |
| POST | `/api/plans/preview` | Calcula actividades futuras y horarios omitidos por pasados. |
| GET / POST | `/api/plans` | Lista y crea recordatorios. |
| GET / PATCH / DELETE | `/api/plans/{id}` | Detalle con actividades, edición (recalcula pendientes si cambia la planificación) y borrado. |
| GET | `/api/occurrences?status=&plan_id=&category_id=` | Lista actividades del usuario. |
| POST | `/api/occurrences/{id}/complete` | Marca como hecha (idempotente). |
| POST | `/api/occurrences/{id}/skip` | Omite una actividad pendiente. |
| POST | `/webhooks/telegram` | Webhook del bot; requiere el secreto de Telegram. |
| POST | `/internal/tick` | Latido externo de QStash: verifica `Upstash-Signature`, ejecuta un ciclo del scheduler y devuelve `{"ok":true,"processed":N}`. Sin firma válida responde 401; sin configurar, 503. |

Ejemplo de creación de recordatorio:

```json
{
  "category_id": "UUID",
  "title": "Tomar pastilla",
  "description": "Con comida",
  "start_date": "2026-12-18",
  "duration_days": 5,
  "times": ["09:00", "21:00"],
  "timezone": "America/Caracas",
  "nudge_interval_minutes": 30,
  "max_nudges": 3
}
```

Límites: duración 1–365 días, 1–10 horarios por día, máximo 1000 actividades por recordatorio, reavisos 0–10, intervalo 5–720 minutos, título 120 caracteres, descripción 1500.

## Pruebas

```bash
go vet ./...
go test ./...
```

Las pruebas cubren generación de actividades (incluido el ejemplo de 10 actividades y zonas horarias), horas de silencio, scheduler con SQLite real y canal falso (reavisos, límite, silencio, cancelación al completar, siguiente actividad que reemplaza reavisos anteriores, reintentos 429, bloqueo 403), clasificación de errores de Telegram, validación de Login Widget/Mini App, carga de `.env`, validación de configuración de QStash, firma JWT de QStash (clave actual/siguiente, expiración, destino, cuerpo alterado) y el endpoint `/internal/tick` (200, 401, 500 y 503), además de un flujo HTTP completo con webhook simulado.

## Render Free + QStash (latido externo)

Render Free duerme un Web Service tras 15 minutos sin tráfico entrante y lo despierta en ~1 minuto. Para un backend de recordatorios eso es un problema, así que se usa **QStash** como reloj externo:

```text
QStash (cron */5 * * * *) ──POST firmado──► /internal/tick
                                              │
                                              ├─► scheduler.RunOnce()  (procesa avisos vencidos)
                                              └─► Render recibe tráfico cada 5 min → no se duerme

Scheduler interno (cada 20 s) sigue activo mientras la instancia está despierta
```

- Cada tick es una petición HTTP entrante, así que Render no alcanza los 15 minutos de inactividad.
- `/internal/tick` valida la cabecera `Upstash-Signature` (JWT HS256 con `iss=Upstash`, `sub` igual a `PUBLIC_API_URL + "/internal/tick"`, vigencia `exp`/`nbf` y hash SHA-256 del cuerpo) usando `QSTASH_CURRENT_SIGNING_KEY` o `QSTASH_NEXT_SIGNING_KEY`, y luego ejecuta `scheduler.RunOnce()`. Los leases de la base evitan envíos duplicados si el scheduler interno y el tick coinciden.
- Si Render estaba dormido, el tick lo despierta; el arranque en frío puede tardar ~1 minuto, por lo que el schedule usa timeout de 60 s y 2 reintentos. Al arrancar, el scheduler interno también ejecuta un ciclo inmediatamente y luego cada 20 s.
- Si QStash dejara de enviar ticks, Render se dormiría a los 15 minutos; los avisos no se pierden: se procesan cuando la instancia despierte por una visita a la app o por el siguiente tick.
- **Consumo:** `*/5 * * * *` son ~288 entregas/día de las 1.000 gratuitas de QStash (cada reintento cuenta). Un JWT de QStash caduca a los 5 minutos.
- **Cupo de Render:** la instancia permanece despierta 24/7, ~744 h de las 750 gratuitas en un mes de 31 días. Debe ser el único servicio free del workspace; si se agota el cupo, Render suspende los servicios free hasta el mes siguiente.
- El backend **no necesita** `QSTASH_TOKEN`: ese token solo se usa para crear el schedule. En Render solo se guardan las claves de firma.

### Pasos de despliegue

1. Crea el Web Service en Render desde el repositorio `recordapp-api` (runtime **Docker**, plan Free, health check `/healthz`).
2. Configura estas variables en Render:
   - `APP_ENV=production`
   - `TURSO_DATABASE_URL`, `TURSO_AUTH_TOKEN`
   - `TELEGRAM_BOT_TOKEN`, `TELEGRAM_BOT_USERNAME`, `TELEGRAM_WEBHOOK_SECRET`
   - `WEBAPP_URL=https://<tu-frontend>`, `CORS_ORIGINS=https://<tu-frontend>`
   - `PUBLIC_API_URL=https://<tu-servicio>.onrender.com`
   - `QSTASH_CURRENT_SIGNING_KEY`, `QSTASH_NEXT_SIGNING_KEY` (QStash → Signing Keys en la consola de Upstash)
   - Deja `SCHEDULER_ENABLED` sin definir (se activa con el token del bot) y no definas `DEV_AUTH`.
3. Despliega y comprueba `https://<tu-servicio>.onrender.com/healthz`.
4. Registra el webhook de Telegram (desde tu máquina, exportando las variables o creando un `.env` temporal; las variables exportadas tienen prioridad sobre `.env`):

   ```bash
   TELEGRAM_WEBHOOK_URL=https://<tu-servicio>.onrender.com/webhooks/telegram go run ./cmd/botsetup
   ```

   Las variables `TELEGRAM_BOT_TOKEN`, `TELEGRAM_BOT_USERNAME` y `WEBAPP_URL` deben estar disponibles para ese comando.
5. Crea el schedule en la consola de Upstash (QStash → Schedules → Create) o con la API:

   ```bash
   curl -X POST "https://qstash.upstash.io/v2/schedules/https://<tu-servicio>.onrender.com/internal/tick" \
     -H "Authorization: Bearer $QSTASH_TOKEN" \
     -H "Upstash-Cron: */5 * * * *" \
     -H "Upstash-Retries: 2" \
     -H "Upstash-Timeout: 60s" \
     -H "Content-Type: application/json" \
     -d '{}'
   ```

   El destino debe coincidir **exactamente** con `PUBLIC_API_URL + "/internal/tick"` (sin barra final adicional). Upstash puede tardar hasta 60 segundos en activar el schedule.
6. Verifica en los logs de Render que aparece `tick externo de QStash habilitado` y peticiones `POST /internal/tick` con estado `200`; en QStash, el schedule debe mostrar entregas correctas (`{"ok":true,"processed":N}`).
   - `401`: la URL de destino no coincide con `PUBLIC_API_URL + "/internal/tick"` o las claves de firma no son las del proyecto de QStash.
   - `503`: faltan claves de QStash, `PUBLIC_API_URL` o el token del bot.
   - `500`: falló el scheduler; QStash reintenta según el schedule.
7. Para rotar las claves de firma, copia la clave actual y la siguiente desde Upstash a `QSTASH_CURRENT_SIGNING_KEY` y `QSTASH_NEXT_SIGNING_KEY` en Render. El verificador acepta ambas.
8. Para pausar los avisos, pausa o elimina el schedule en Upstash: Render se dormirá a los 15 minutos y los avisos se procesarán cuando despierte.

> **Importante:** no uses QStash para programar cada aviso individualmente. El plan gratuito limita el retraso a 7 días por mensaje, cada entrega o reintento consume cuota y habría que gestionar cancelaciones al editar recordatorios. El tick cada 5 minutos es más simple y suficiente.

### Docker / host siempre activo

En un host que no duerme (Fly.io, Railway, VPS, Render Starter) el scheduler interno basta y no necesitas QStash ni las variables `PUBLIC_API_URL`/`QSTASH_*`.

```bash
docker build -t recordapp-api .
docker run --rm -p 8080:8080 --env-file .env recordapp-api
```

- Define `APP_ENV=production`, `CORS_ORIGINS` con el dominio real del frontend, `WEBAPP_URL` HTTPS, credenciales de Turso y del bot.
- Expón solo el puerto de la API detrás de HTTPS.
- Usa una sola instancia del scheduler al inicio; si escalas horizontalmente, el lease de los trabajos evita envíos duplicados en operación normal.
- Healthcheck: `GET /healthz`.
- El contenedor incluye `api` y `botsetup`; puedes ejecutar `botsetup` como tarea puntual con las mismas variables de entorno.

## Seguridad

- Sesiones y tokens de vinculación se generan con 256/192 bits de aleatoriedad y se guardan como hash SHA-256; los de vinculación son de un solo uso y caducan a los 10 minutos.
- El webhook compara el secreto en tiempo constante; sin él responde 401/503.
- `/internal/tick` exige una firma `Upstash-Signature` válida (HMAC SHA-256 con clave actual o siguiente, emisor, destino, vigencia y hash del cuerpo). Sin firma válida responde 401 y no ejecuta el scheduler; la firma no se registra en los logs.
- Todas las consultas de negocio filtran por `user_id`; los callbacks de Telegram comprueban la propiedad de la actividad.
- CORS con lista explícita de orígenes, cabeceras de seguridad, límite de tamaño de cuerpo y rate limit en endpoints de autenticación.
- No se registran cuerpos, tokens ni query strings en los logs.

## Canales futuros (WhatsApp, etc.)

El scheduler depende de la interfaz `notify.Channel` y cada trabajo incluye la columna `channel`. Para añadir WhatsApp Cloud API u otro destino:

1. Implementar `notify.Channel` (y su manejo de callbacks/webhooks si los necesita).
2. Registrar el canal en la construcción del scheduler/despachador.
3. Añadir la vinculación del destino en `channel_connections`.

WhatsApp Cloud API de Meta no es gratuito para recordatorios iniciados por el negocio: requiere cuenta Business, número dedicado, plantillas aprobadas y tiene coste por mensaje. No se deben usar librerías no oficiales (Baileys/WhatsApp Web) por riesgo de bloqueo.

## Publicar en GitHub

```bash
gh repo create recordapp-api --private --source=. --remote=origin --push
# o, si el remoto ya existe:
git remote add origin git@github.com:<usuario>/recordapp-api.git
git push -u origin main
```

El workflow de CI (`.github/workflows/ci.yml`) ejecuta `go vet`, `go test` y `go build` en cada push y pull request.
