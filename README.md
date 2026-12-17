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
internal/domain/      modelos, validaciones, generación de actividades y horas de silencio
internal/httpapi/     rutas REST, CORS, auth, rate limit y webhook
internal/notify/      interfaz Channel + adaptador Telegram (base para WhatsApp u otros)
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
set -a && source .env && set +a
go run ./cmd/api
```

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

Las pruebas cubren generación de actividades (incluido el ejemplo de 10 actividades y zonas horarias), horas de silencio, scheduler con SQLite real y canal falso (reavisos, límite, silencio, cancelación al completar, siguiente actividad que reemplaza reavisos anteriores, reintentos 429, bloqueo 403), clasificación de errores de Telegram, validación de Login Widget/Mini App y un flujo HTTP completo con webhook simulado.

## Despliegue

El backend debe ejecutarse como proceso siempre activo (no serverless) por el webhook y el scheduler.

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
