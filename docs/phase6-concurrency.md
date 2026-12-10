# Phase 6 — Concurrence par drop

- `dropLocks` protège chaque drop indépendamment. Le mutex du registre ne protège que la map et les références, jamais SQL.
- Les références comptent aussi les goroutines en attente. L'entrée disparaît quand la dernière référence est libérée : pas de registre croissant avec l'historique des drops.
- Reserve et Cancel utilisent le même verrou. Cancel effectue d'abord une lecture de la commande et un contrôle de propriété ; le repository revérifie le propriétaire et le statut dans sa transaction. Le drop_id est immuable dans l'API.
- Les verrous PostgreSQL, transactions, contraintes et ordre de verrouillage drop puis commande restent inchangés. Ils protègent aussi les différentes instances du serveur.
- Limites : `sync.Mutex.Lock` n'est pas annulable pendant l'attente ; le contexte est contrôlé après acquisition. Le pool SQL reste limité à 20 connexions. Les annulations ont une lecture SQL supplémentaire. Aucun gain réel de débit n'est présumé.

## Validation

```sh
go vet ./...
go test -race -count=1 ./...
go test -race -count=1 -v ./internal/repositories -run 'TestPostgres(OrderConcurrency|MultiDropMixedConcurrency)$'
go test -run '^$' -bench '^BenchmarkDropLocks$' -benchtime=1s -count=3 ./internal/services
```

Les tests PostgreSQL exigent TEST_DATABASE_URL vers une base dédiée suffixée `_test`. Le test multi-drop lance 160 opérations sur 4 drops via deux instances indépendantes et vérifie la conservation du stock. Le nombre de nouvelles réservations peut varier selon l'ordre des annulations. Le benchmark compare les verrous avec un délai simulé de 1 ms, pas les performances HTTP ou PostgreSQL.
