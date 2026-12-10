# DropZone — API de ventes flash

Projet du module Développement Web et API avec Go. Une API REST JSON et un simulateur de ruée permettent de démontrer la gestion concurrente d'un stock limité, l'authentification, les réservations temporaires et les paiements asynchrones simulés. Aucun paiement réel.

## Démarrage rapide (Linux)

Prérequis : version de Go indiquée dans `go.mod` (1.27.0), Docker et le plugin Compose, `bash`, `openssl`, `curl`. Un compilateur C (ex. GCC) est nécessaire pour `go test -race` sur Linux amd64. Python 3 et `ss` (iproute2) sont nécessaires uniquement pour la démo automatisée. Le serveur repose sur `net/http`, `database/sql`, pgx, bcrypt et JWT ; pas de framework web.

Depuis la racine du dépôt cloné, dans Bash :

```bash
# Ne pas écraser une configuration locale existante.
if [ ! -f .env ]; then
  umask 077
  cp .env.example .env
  password=$(openssl rand -hex 24)
  secret=$(openssl rand -hex 32)
  sed -i "s/CHANGE_ME/$password/g; s/^JWT_SECRET=$/JWT_SECRET=$secret/" .env
  unset password secret
fi
set -a
source .env
set +a
docker compose up -d --wait postgres
go mod download
go run ./cmd/migrate
go run ./cmd/api
```

Les migrations versionnées sont appliquées une seule fois dans l'ordre. Ne pas lancer deux migrateurs simultanément. PostgreSQL conserve ses données dans un volume Docker ; ne pas effacer ce volume pour une mise à jour normale. Si le volume existait déjà, conserver ses identifiants. Le port PostgreSQL est publié sur la boucle locale (5433 par défaut). Le serveur HTTP écoute sur toutes les interfaces : utiliser uniquement un environnement de développement de confiance. Pour une exposition publique il faudrait notamment TLS, rate limiting, limitation des ressources et gestion opérationnelle des secrets.

Dans un second terminal :

```bash
curl -i http://127.0.0.1:8080/health
```

Réponse `200` et `{"status":"ok"}` : contrôle de vie HTTP, pas une vérification SQL continue. Si 8080 est occupé, lancer le serveur avec `PORT=18083 go run ./cmd/api` après chargement de `.env` et adapter les URLs. `Ctrl+C` déclenche l'arrêt propre.

## Configuration

Le fichier `.env` est ignoré par Git et n'est pas chargé automatiquement par Go. Utiliser `set -a; source .env; set +a` dans Bash ou fournir les variables via l'environnement. Les exemples ci-dessous n'incluent aucun secret réel. Les variables de Docker Compose définissent les identifiants de PostgreSQL, et `DATABASE_URL` doit correspondre. Encoder les caractères spéciaux d'un mot de passe dans l'URL.

| Variable | Défaut / contrainte |
|---|---|
| `POSTGRES_DB`, `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_PORT` | Compose : dropzone, dropzone, mot de passe local à choisir, 5433 |
| `DATABASE_URL` | obligatoire (URL PostgreSQL) |
| `PORT` | 8080 |
| `JWT_SECRET` | obligatoire, au moins 32 octets |
| `JWT_EXPIRATION` | 24h, durée Go positive |
| `PAYMENT_WORKERS` | 4 (1–64) |
| `PAYMENT_QUEUE_SIZE` | 32 (1–1024) |
| `PAYMENT_FAILURE_PERCENT` | 10 (0–100) |
| `RESERVATION_TTL` | 5m (1ms–24h) |
| `EXPIRATION_INTERVAL` | 250ms (10ms–1m) |
| `TEST_DATABASE_URL` | facultatif, base dédiée suffixée `_test` |
| `DEMO_DATABASE_URL` | facultatif, base locale `dropzone_demo` pour `scripts/demo.sh` |

TTL et intervalle ont une précision à la microseconde. Toutes les instances qui partagent une base doivent utiliser le même TTL. Modifier le TTL affecte aussi les réservations antérieures encore `reserved`.

## Contrat REST

[OpenAPI 3.0.3 — docs/openapi.yaml](docs/openapi.yaml), importable dans Swagger Editor ou Postman. Les endpoints métier utilisent les objets JSON `User`, `Drop`, `Order`, `DropStats` et les enveloppes paginées. Les erreurs des handlers et middlewares ont la forme `{"error":"Conflict","message":"..."}`. Les erreurs générées directement par le routeur HTTP (route inconnue ou méthode non autorisée) et par le protocole peuvent être en texte brut. Les routes de paiement, réservation et annulation n'exigent pas de corps JSON.

| Méthode et route | Autorisation | Succès |
|---|---|---|
| GET `/health` | public | 200 |
| POST `/auth/register` | public | 201 |
| POST `/auth/login` | public | 200 + token |
| GET `/drops` | public | 200 |
| GET `/drops/{id}` | public | 200 |
| POST `/drops` | seller | 201 + Location |
| PATCH `/drops/{id}` | seller propriétaire, avant ouverture | 200 |
| DELETE `/drops/{id}` | seller propriétaire, avant ouverture | 204 |
| GET `/drops/{id}/stats` | seller propriétaire | 200 |
| POST `/drops/{id}/orders` | buyer | 201 + Location |
| GET `/orders/{id}` | buyer propriétaire | 200 |
| GET `/me/orders` | authentifié | 200 |
| POST `/orders/{id}/pay` | buyer propriétaire, réservé non échu | 202 + Location |
| POST `/orders/{id}/cancel` | buyer propriétaire, réservé non échu | 200 |

Pagination `page=1&limit=20`, limite 1–100, offset représentable en `int`. Les drops acceptent `status=upcoming|live|sold_out|closed`. Le prix est exprimé en centimes ; les dates sont RFC3339. Le produit est obligatoire (1–200 caractères après trim), description ≤ 2 000, prix > 0, stock ≥ 0, et `closes_at` optionnel postérieur à `opens_at`. Le montant maximal du stock doit tenir dans un entier signé de 64 bits. Un drop sans date de fermeture reste ouvert après son heure d'ouverture (sauf stock épuisé). Un vendeur ne fournit jamais son ID dans le corps : il est extrait du JWT. Un PATCH envoie uniquement les champs à modifier ; `closes_at: null` supprime la date de fermeture.

Exemple d'inscription et de connexion (adresse et mot de passe de démonstration uniquement) :

```bash
curl -i http://127.0.0.1:8080/auth/register -H 'Content-Type: application/json' \
  -d '{"email":"seller@example.test","password":"ExempleLocal123!","role":"seller"}'
curl -s http://127.0.0.1:8080/auth/login -H 'Content-Type: application/json' \
  -d '{"email":"seller@example.test","password":"ExempleLocal123!"}'
```

Copier le champ `token` dans une variable shell `TOKEN` sans le commiter. Exemple de création d'une vente ouvrant maintenant (GNU date sous Linux) :

```bash
curl -i http://127.0.0.1:8080/drops -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d "{\"product\":\"Sneakers\",\"price_cents\":1000,\"initial_stock\":100,\"opens_at\":\"$(date -u +%Y-%m-%dT%H:%M:%SZ)\"}"
```

L'inscription normalise l'e-mail, impose les rôles `buyer`/`seller` et un mot de passe de 12–72 octets. Bcrypt stocke un hash ; le JWT HS256 signé contient `sub`, `role`, `iat`, `exp`, pas de mot de passe. Les jetons ne sont pas chiffrés. Une commande d'un autre acheteur est inaccessible (403).

## Règles métier

`reserved` → `payment_pending` → `paid` ou `payment_failed`. Depuis `reserved`, une annulation ou une expiration rend une paire (`cancelled`, `expired`). Le refus de paiement rend également une paire. Un état terminal ne rend jamais deux fois le stock. Un acheteur ne possède qu'un enregistrement par drop, même après annulation, refus ou expiration : choix d'unicité permanente conservé par le projet. Un nouveau buyer peut reprendre le stock libéré.

Invariant : `reserved + payment_pending + paid + available_stock = initial_stock`. Réservation et restitution sont atomiques. Le Mutex par drop protège les réservations et annulations dans une instance ; transactions PostgreSQL et contrainte UNIQUE protègent entre instances. Voir [architecture](docs/architecture.md).

## Simulateur Rush

Sur une API locale et sans trafic extérieur, avec `RESERVATION_TTL=10m` et idéalement `PAYMENT_WORKERS=8` :

```bash
go run ./cmd/rush -url http://127.0.0.1:18083 -stock 10 -buyers 50 -workers 20 -scenario rush
go run ./cmd/rush -url http://127.0.0.1:18083 -stock 100 -buyers 1000 -workers 200 -scenario both
```

Adapter le port à l'API en cours. `-scenario duplicate` teste un seul buyer et 50 requêtes (utiliser `-workers 50` ou plus). En mode `both`, les deux scénarios utilisent des drops distincts et un buyer supplémentaire. `-drop ID` exige un drop live intégralement disponible et le jeton du vendeur propriétaire (`RUSH_SELLER_TOKEN`) ou ses identifiants (`RUSH_SELLER_EMAIL`, `RUSH_SELLER_PASSWORD`). Utiliser `go run ./cmd/rush -help`. Le programme crée les comptes avant le benchmark, mesure uniquement les réservations, puis lance et vérifie les paiements. Toute erreur anormale ou violation de l'invariant produit un code de sortie 1. Les données de simulation restent en base. Voir [Rush](docs/phase9-rush.md) et [résultats mesurés](docs/benchmark.md).

## Tests et démonstration

Créer une base PostgreSQL dédiée (si elle n'existe pas déjà) :

```bash
docker compose exec -T postgres sh -c 'createdb -U "$POSTGRES_USER" dropzone_test'
```

Dans Bash, après chargement de `.env`, définir l'URL de test à partir de l'URL locale en remplaçant uniquement le nom de la base (si l'URL utilise le nom standard `dropzone`) :

```bash
export TEST_DATABASE_URL="${TEST_DATABASE_URL:-${DATABASE_URL/\/dropzone\?/\/dropzone_test?}}"
go vet ./...
go test -race -count=1 -v ./...
```

Vérifier que l'URL désigne réellement la base `_test` ; si vous avez personnalisé le nom, définir `TEST_DATABASE_URL` explicitement. Les tests PostgreSQL sont ignorés si cette variable est absente. Ils vérifient le nom de la base et utilisent des données ou schémas de test dédiés. `go test ./...` seul ne prouve donc pas que PostgreSQL a été testé. La CI GitHub Actions démarre son propre PostgreSQL 17 et exécute les tests avec `-race`.

Pour une démonstration automatisée, créer une **autre** base locale `dropzone_demo` (si elle n'existe pas déjà). Ne pas utiliser une base de production.

```bash
docker compose exec -T postgres sh -c 'createdb -U "$POSTGRES_USER" dropzone_demo'
bash scripts/demo.sh          # rapide : 50 buyers, doublons, expiration, paiement et droits
bash scripts/demo.sh --full   # 1 000 buyers et scénario doublons, puis tests HTTP
```

Le script charge `.env`, dérive l'URL locale `dropzone_demo` (ou utilise `DEMO_DATABASE_URL`), applique les migrations, compile les binaires, lance une seule API sur 18083, vérifie `/health`, exécute les tests et arrête ses propres processus. Le port doit être libre. Les données restent dans `dropzone_demo`. Le script change temporairement le TTL et le taux de refus uniquement pour ses processus. Ne lancer qu'une démo à la fois. Les étapes individuelles sont documentées dans [paiement](docs/phase7-payment.md) et [expiration](docs/phase8-expiration.md).

## Documentation et limites

- [Architecture et invariants](docs/architecture.md)
- [Contrat OpenAPI](docs/openapi.yaml)
- [Mesures de performance](docs/benchmark.md)
- [Guide de soutenance](docs/soutenance.md)
- [Audit de finalisation](docs/phase10-audit.md)

Le système est pédagogique : paiement aléatoire et simulé, pas de passerelle bancaire, pas de garantie exactement-une-fois de la simulation entre plusieurs instances, pas de gestion de secrets de production ni limitation de débit. Les tests vérifient des cas précis et des instantanés ; l'argument de sûreté repose aussi sur les transactions et contraintes. Voir les documents de phase pour les choix et les compromis.
