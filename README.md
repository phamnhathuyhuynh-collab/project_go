# DropZone

DropZone est une API REST de ventes flash écrite en Go. Le développement se fait progressivement pour garder une architecture compréhensible et présentable.

## Phases 2 à 4 : PostgreSQL, authentification et drops

L'API utilise `database/sql` avec le driver pgx. Au démarrage, elle ouvre un pool PostgreSQL, vérifie la connexion avec `PingContext`, puis valide la configuration JWT. Elle expose la santé, l'authentification et les routes de consultation et gestion des ventes flash.

## Prérequis

- Go 1.27 ou version compatible avec `go.mod`.
- Docker avec Docker Compose.
- `psql` est pratique pour inspecter les contraintes et les données.

## Configuration et PostgreSQL

Copier le fichier d'exemple puis choisir un mot de passe local :

```bash
cp .env.example .env
```

`POSTGRES_PORT` permet de choisir le port hôte (5433 par défaut) sans modifier les autres conteneurs. Compose démarre uniquement le service `postgres` de ce projet, avec le volume persistant `dropzone_postgres_data` et un healthcheck.

```bash
docker compose up -d postgres
docker compose ps
```

La configuration Go doit recevoir le même `DATABASE_URL` que les identifiants choisis. Pour charger `.env` dans le shell :

```bash
set -a
source .env
set +a
```

Le fichier `.env` est ignoré par Git. Ne pas y mettre de secret partagé ou de production.

L'API exige également un secret JWT aléatoire d'au moins 32 octets. L'exemple le laisse vide volontairement ; il ne s'agit pas d'une valeur par défaut. Générer un secret local et le copier dans `JWT_SECRET` de `.env` :

```bash
openssl rand -hex 32
```

`JWT_EXPIRATION` vaut `24h` par défaut. Une valeur non positive ou mal formée fait échouer le démarrage.

## Migrations

Les migrations SQL versionnées sont dans `migrations/`. La commande ci-dessous crée `schema_migrations`, exécute chaque fichier `.sql` une seule fois dans l'ordre et conserve son historique. Chaque migration est exécutée dans une transaction. Elle ne supprime pas les tables ni les données.

```bash
go run ./cmd/migrate
```

Vérifier le schéma obtenu :

```bash
psql "$DATABASE_URL" -c '\dt'
psql "$DATABASE_URL" -c 'SELECT version, applied_at FROM schema_migrations ORDER BY version;'
```

## Lancer l'API

L'API requiert une base joignable et `DATABASE_URL` configurée :

```bash
go run ./cmd/api
```

Le port par défaut est 8080. Si ce port est occupé, choisir un autre port :

```bash
PORT=18080 go run ./cmd/api
curl -i http://localhost:18080/health
```

La réponse de santé est `200 OK` avec `{"status":"ok"}`.

## Gestion des drops

Les routes publiques `GET /drops` et `GET /drops/{id}` permettent de parcourir les ventes. La liste accepte `status=upcoming|live|sold_out|closed`, `page` (1 par défaut) et `limit` (20 par défaut, maximum 100). La réponse est une enveloppe `items`, `page`, `limit`, `total`, triée par `created_at` puis `id` décroissants.

```bash
curl 'http://localhost:18080/drops?status=live&page=1&limit=20'
curl http://localhost:18080/drops/1
```

Un seller connecté peut créer un drop, le modifier ou le supprimer avant son ouverture. L'identifiant vendeur vient des claims JWT ; les champs `id` et `seller_id` sont refusés dans le JSON d'écriture. La création renvoie `201 Created` et `Location: /drops/{id}`. Le stock disponible initial est défini par le serveur comme égal au stock initial.

```bash
curl -i http://localhost:18080/drops \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"product":"Sneakers","description":"Édition limitée","price_cents":12999,"initial_stock":50,"opens_at":"2030-06-01T10:00:00Z","closes_at":"2030-06-01T12:00:00Z"}'

curl -X PATCH http://localhost:18080/drops/1 \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"price_cents":11999,"initial_stock":60}'

curl -i -X DELETE http://localhost:18080/drops/1 \
  -H "Authorization: Bearer $TOKEN"
```

Les vendeurs ne peuvent modifier ou supprimer que leurs propres drops et seulement avant `opens_at`. La transaction verrouille le drop avant la vérification et l'écriture. Lors d'un changement de stock initial, le nombre de paires déjà attribuées (`initial_stock - available_stock`) est conservé ; une baisse qui passerait sous ce nombre est refusée.

Le statut est calculé ainsi : avant `opens_at`, `upcoming` ; à partir de l'ouverture et avant la fermeture, `live` si du stock reste ou `sold_out` sinon ; à partir de `closes_at`, `closed`. Le champ optionnel `closes_at` a été ajouté par la migration `002_add_drop_closes_at.sql`, sans modifier la migration initiale. Un drop sans date de fermeture n'est jamais fermé automatiquement : il reste `live` ou `sold_out` après son ouverture.

Les statistiques sont réservées au propriétaire du drop :

```bash
curl http://localhost:18080/drops/1/stats \
  -H "Authorization: Bearer $TOKEN"
```

Une seule requête SQL agrégée lit le stock, les commandes par statut et le chiffre d'affaires. `revenue_cents` ne somme que le prix des commandes `paid`.

## Inscription et connexion

Les e-mails sont retirés des espaces aux extrémités puis convertis en minuscules avant stockage et recherche. L'inscription accepte seulement les rôles `buyer` et `seller`. Le mot de passe doit contenir de 12 à 72 octets (limite de bcrypt). Le hash bcrypt est stocké ; le mot de passe et son hash ne sont jamais renvoyés par l'API. Une contrainte SQL d'unicité et le traitement de l'erreur PostgreSQL rendent les inscriptions concurrentes au même e-mail sûres.

```bash
curl -i http://localhost:18080/auth/register \
  -H 'Content-Type: application/json' \
  -d '{"email":"buyer@example.com","password":"ExamplePassword123!","role":"buyer"}'

curl -i http://localhost:18080/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"buyer@example.com","password":"ExamplePassword123!"}'
```

L'inscription renvoie `201 Created` avec l'identifiant, l'e-mail normalisé et le rôle. La connexion renvoie un jeton Bearer signé avec HS256. Les identifiants invalides produisent le même message `401 Unauthorized`, que l'e-mail soit inconnu ou que le mot de passe soit faux.

Envoyer le jeton aux futures routes protégées ainsi :

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:18080/route-protegee
```

L'authentification vérifie le jeton et place l'identifiant et le rôle dans le contexte HTTP. L'autorisation utilise ensuite `RequireRole` pour refuser (`403 Forbidden`) un rôle authentifié mais insuffisant. Les middlewares sont prêts pour les routes des phases suivantes.

Bcrypt sert à hacher un mot de passe de façon non réversible : le serveur compare ensuite le mot de passe fourni au hash. Un JWT est un jeton signé, non chiffré, qui transporte l'identifiant, le rôle et les dates `iat` et `exp` ; il permet d'authentifier les requêtes suivantes et ne contient aucun mot de passe.

## Modèle de données et choix métier

- `users` stocke une adresse e-mail unique, un hash de mot de passe et un rôle `buyer` ou `seller`.
- `drops` stocke le prix en centimes et impose les bornes du stock par contraintes SQL.
- `orders` référence un acheteur et un drop, et limite les statuts à ceux du projet.
- Les clés étrangères empêchent de supprimer les utilisateurs, drops ou commandes référencés.
- Les repositories sont de petits adaptateurs SQL paramétrés. Ils retournent les erreurs SQL (dont `sql.ErrNoRows`) encapsulées pour permettre aux appels futurs de les traiter.

Le sujet n'indique pas si un acheteur peut recommander après expiration, annulation ou paiement refusé. Deux politiques courantes sont possibles : une unicité permanente par acheteur et drop, ou une unicité limitée aux commandes actives (`reserved`, `payment_pending`, `paid`) via un index unique partiel. La migration initiale retient l'unicité permanente, alignée sur la règle générale « un acheteur ne peut obtenir qu'une paire par drop ». Cette décision pourra être modifiée par une migration après validation fonctionnelle.

## Tests

Tests unitaires et HTTP :

```bash
go test ./...
go test -race ./...
```

Les tests d'intégration PostgreSQL sont ignorés si `TEST_DATABASE_URL` n'est pas renseignée. Avant toute écriture, ils comparent le résultat de `SELECT current_database()` au nom de la base indiqué par cette variable et exigent un suffixe `_test`. Créer une base dédiée dans le conteneur local :

```bash
docker compose exec postgres createdb -U "$POSTGRES_USER" dropzone_test
TEST_DATABASE_URL=postgres://dropzone:CHANGE_ME@localhost:5433/dropzone_test?sslmode=disable go test -race ./internal/database -run TestPostgres -count=1 -v
```

Remplacer les identifiants et le port si `.env` a été personnalisé. Les tests vérifient les tables, les repositories, les contraintes, l'idempotence des migrations, l'inscription et la connexion, les drops et les statistiques, ainsi que deux inscriptions concurrentes au même e-mail. Ils suppriment uniquement leurs propres lignes de test.

## Commandes de qualité

```bash
go fmt ./...
go vet ./...
go test ./...
go test -race ./...
```

## Paiement asynchrone (phase 7)

Voir [la documentation de paiement](docs/phase7-payment.md) pour les variables `PAYMENT_WORKERS`, `PAYMENT_QUEUE_SIZE`, `PAYMENT_FAILURE_PERCENT`, la reprise et l'arrêt propre. `POST /orders/{id}/pay` (Bearer buyer) renvoie 202 et `GET /orders/{id}` permet de suivre le statut. Le paiement est uniquement simulé.

## Expiration des réservations (phase 8)

`RESERVATION_TTL` (5m) fixe la durée d'une réservation et `EXPIRATION_INTERVAL` (250ms) l'intervalle du balayage en arrière-plan. Les commandes `reserved` échues deviennent `expired` et rendent une paire ; un paiement tardif est refusé avec 409. Voir [la documentation d'expiration](docs/phase8-expiration.md) pour les choix de concurrence et la démonstration.

## Simulateur rush (phase 9)

Le simulateur Go crée des acheteurs, lance les réservations concurrentes, déclenche les paiements et vérifie le stock et le chiffre d'affaires. Il crée par défaut son propre drop de test. Utiliser une API locale et un TTL suffisamment long, par exemple `RESERVATION_TTL=10m`.

```bash
go run ./cmd/rush -url http://localhost:18083 -stock 100 -buyers 1000 -workers 200 -scenario both
```

Voir [la documentation rush](docs/phase9-rush.md) pour les options, les identifiants vendeur, la méthodologie de mesure et les tests.
