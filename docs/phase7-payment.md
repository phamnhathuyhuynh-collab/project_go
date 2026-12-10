# Phase 7 — Paiement asynchrone

`POST /orders/{id}/pay` (JWT buyer propriétaire) passe une commande `reserved` à `payment_pending` et répond `202 Accepted`, avec `Location: /orders/{id}`. Lire `GET /orders/{id}` pour suivre le résultat. Un autre acheteur reçoit 403, une commande inexistante 404, un statut incompatible 409.

La transaction PostgreSQL est validée avant la réponse 202. Le dispatcher relit les identifiants `payment_pending` au démarrage et toutes les 100 ms (ou après une nouvelle demande), les transmet à un channel borné. Le registre local évite d'empiler des jobs déjà planifiés. Si le channel est plein, les commandes restent en base et sont reprises plus tard ; aucune requête n'attend la simulation. Les workers simulent un délai de 300 à 900 ms et 10 % de refus par défaut. Un refus rend une paire dans la même transaction que le changement de statut ; la transition SQL conditionnelle empêche une double restitution. Les verrous sont toujours pris dans l'ordre drop puis commande. Le stock d'une commande payée n'est pas décrémenté une deuxième fois.

| Variable | Défaut | Bornes |
|---|---:|---|
| PAYMENT_WORKERS | 4 | 1–64 |
| PAYMENT_QUEUE_SIZE | 32 | 1–1024 |
| PAYMENT_FAILURE_PERCENT | 10 | 0–100 |

0 et 100 permettent de tester de manière déterministe. Aucun paiement réel. Les erreurs SQL lors du traitement laissent la commande pending pour une nouvelle tentative. Plusieurs instances peuvent simuler le même paiement mais une seule transition finale modifie la base ; ne pas utiliser ce modèle avec un prestataire de paiement réel sans mécanisme de revendication/idempotence externe. Une file très chargée peut laisser un reliquat durable au moment de l'arrêt.

Sur SIGINT/SIGTERM : `http.Server.Shutdown` arrête les admissions et attend les requêtes (10 s avant fermeture forcée) ; le service de paiement arrête son dispatcher, ferme le channel et attend les workers via `sync.WaitGroup`. Les jobs déjà placés dans le channel sont traités ; les commandes encore pending en base sont reprises au prochain démarrage. La base reste ouverte jusqu'à la fin des workers. Aucun changement de schéma. L'expiration des réservations et le contrôle du délai de paiement seront traités en phase 8.

Tests : `go vet ./...`, `go test -race -count=1 ./...`, `go test -race -count=1 -v ./internal/repositories -run TestPostgresPayments`. Comme avant, les tests SQL nécessitent une base `_test` et `TEST_DATABASE_URL`.

Test HTTP local déterministe (Python 3, facultatif) : compiler `go build -o /tmp/dropzone-phase7-api ./cmd/api`, charger `.env`, lancer `PORT=18082 PAYMENT_FAILURE_PERCENT=0 /tmp/dropzone-phase7-api`, puis `python3 scripts/test_phase7_http.py --expected paid` dans un second terminal. Arrêter l'API avec Ctrl+C ; recommencer avec `PAYMENT_FAILURE_PERCENT=100` et `--expected payment_failed`. Une seule instance de paiement doit utiliser cette base pendant le test. Le script crée des utilisateurs, un drop et une commande de test dans la base de développement ; ils restent dans la base. N'utiliser qu'une base locale de développement.
