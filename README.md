# DropZone

DropZone est une API REST de ventes flash écrite en Go. Le projet est développé progressivement dans le cadre d'un projet universitaire.

## Phase 1 : serveur HTTP minimal

Cette première étape expose `GET /health`, qui renvoie `{"status":"ok"}` avec le statut HTTP 200. Le port est lu depuis la variable d'environnement `PORT` ; sa valeur par défaut est `8080`.

## Prérequis

- Go 1.27 ou une version compatible avec `go.mod`.
- Git pour récupérer et suivre le projet.
- Docker et Docker Compose seront utilisés pour PostgreSQL dans une phase ultérieure.

## Lancer l'API

```bash
go run ./cmd/api
```

Pour choisir un autre port :

```bash
PORT=9090 go run ./cmd/api
```

Puis vérifier l'état du serveur :

```bash
curl -i http://localhost:8080/health
```

Réponse attendue :

```json
{"status":"ok"}
```

## Tests

```bash
go test ./...
```
