# DropZone

DropZone est une API REST de ventes flash écrite en Go. Le développement se fait progressivement pour garder une architecture compréhensible et présentable.

## Phase 2 : PostgreSQL et repositories

L'API utilise `database/sql` avec le driver pgx. La configuration lit `DATABASE_URL` et `PORT`. Au démarrage, l'API ouvre un pool PostgreSQL et vérifie la connexion avec `PingContext`. Les requêtes HTTP de la phase 1 restent disponibles à `GET /health`.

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

Le test d'intégration PostgreSQL est ignoré si `TEST_DATABASE_URL` n'est pas renseignée. Il refuse toute base dont le nom ne finit pas par `_test` et n'est donc jamais dirigé vers la base de développement `dropzone` par erreur. Créer une base dédiée dans le conteneur local :

```bash
docker compose exec postgres createdb -U "$POSTGRES_USER" dropzone_test
TEST_DATABASE_URL=postgres://dropzone:CHANGE_ME@localhost:5433/dropzone_test?sslmode=disable go test ./internal/database -run TestPostgresRepositoriesAndConstraints -v
```

Remplacer les identifiants et le port si `.env` a été personnalisé. Le test applique les migrations, vérifie les tables, les repositories, les contraintes et l'idempotence des migrations. Il supprime uniquement ses propres lignes de test.

## Commandes de qualité

```bash
go fmt ./...
go vet ./...
go test ./...
go test -race ./...
```
