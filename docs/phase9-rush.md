# Phase 9 — Simulateur rush

`cmd/rush` utilise uniquement l'API REST et la bibliothèque standard Go. Il partage un `http.Client`, réutilise les connexions HTTP, distribue les indices par un channel, synchronise les départs et attend les workers via `sync.WaitGroup`. Chaque goroutine écrit dans sa propre case de résultat ; la collecte des statistiques a lieu après le `Wait`.

## Démonstration locale

Arrêter les anciennes instances utilisant la même base. Dans un terminal Bash, charger `.env`, puis démarrer une seule API récente. Utiliser une base locale de développement ou de démonstration ; les tests créent de vrais enregistrements (comptes, drops et commandes) qui restent en base. Ne jamais lancer une ruée contre un service tiers ou de production.

```bash
set -a; source .env; set +a
go build -o /tmp/dropzone-phase9-api ./cmd/api
PORT=18083 RESERVATION_TTL=10m PAYMENT_WORKERS=8 PAYMENT_FAILURE_PERCENT=10 /tmp/dropzone-phase9-api
```

Dans un autre terminal, commencer par une petite ruée, puis exécuter la démonstration complète :

```bash
go run ./cmd/rush -url http://localhost:18083 -stock 10 -buyers 50 -workers 20 -scenario rush
go run ./cmd/rush -url http://localhost:18083 -stock 100 -buyers 1000 -workers 200 -scenario both
```

La préparation crée un vendeur (sauf identifiants fournis) et des acheteurs uniques, puis les connecte. Elle est exclue du benchmark : les opérations bcrypt peuvent prendre plusieurs minutes sur un portable. `-auth-workers` (4 par défaut) limite leur concurrence. Les mots de passe et jetons ne sont pas affichés. Un nouveau drop est créé après cette préparation, avec un prix de 1000 centimes et une fenêtre d'ouverture d'une heure. Le TTL de 10 minutes est volontairement plus long que la ruée ; redémarrer avec `RESERVATION_TTL=5s` séparément pour la démonstration d'expiration.

Pour utiliser un drop existant (`live`, stock intégralement disponible, sans autre trafic), fournir l'identifiant et le jeton du vendeur propriétaire dans `RUSH_SELLER_TOKEN`, ou les variables `RUSH_SELLER_EMAIL` et `RUSH_SELLER_PASSWORD`. Ne pas placer les secrets dans Git ou directement dans l'historique du terminal. `-drop 0` crée le drop automatiquement. `-stock` ne concerne que la création. `-scenario duplicate` utilise un drop de 50 paires (ou un drop existant d'au moins 50 paires). Avec `both`, le second scénario utilise toujours un nouveau drop distinct et un acheteur distinct ; `-workers` limite aussi le scénario doublons, donc utiliser au moins 50 pour envoyer les 50 demandes en concurrence. Le programme utilise un compte vendeur supplémentaire et un acheteur supplémentaire en mode `both`, si nécessaire. Pour obtenir un jeton vendeur réutilisable, utiliser la route `/auth/login` avec un compte vendeur que vous avez créé.

## Mesures et contrôles

- Les réservations sont lancées avant les paiements afin de ne pas recycler le stock pendant la mesure. `201` attendu : min(stock, acheteurs distincts) ; pour le scénario doublons, exactement 1. Tous les autres résultats doivent être `409`. Une erreur de transport, de JSON ou un autre code fait échouer le scénario.
- Les identifiants des commandes et acheteurs sont contrôlés, ainsi que l'absence de doublons. Les statistiques du vendeur sont lues avant la ruée, après la ruée et après les paiements. Conservation vérifiée : reserved + payment_pending + paid + remaining = initial_stock. Cette vérification observe des instantanés ; elle ne constitue pas à elle seule une preuve de l'invariant à tout instant.
- Les paiements sont tous déclenchés (`202`) et suivis par `GET /orders/{id}` jusqu'aux états `paid` ou `payment_failed`. Un refus simulé est normal ; une expiration ou un paiement non terminé avant `-payment-timeout` (3m par défaut) fait échouer le test. Le bilan vérifie le chiffre d'affaires en centimes et la restitution du stock. Le taux de refus n'est pas fixé exactement à 10 %.
- Débit en requêtes/s : nombre de tentatives de réservation / durée totale de la ruée. Latences moyenne, P50, P95 et P99 mesurées autour de chaque requête, à partir de sa prise en charge par un worker, sans le temps passé dans la file d'attente. Il s'agit de mesures côté client ; ni bcrypt ni les paiements ne sont inclus.
- Code de sortie 1 si un scénario échoue, y compris si une survente est détectée. Code 0 si tous les scénarios demandés sont conformes. Aucun nettoyage automatique des données n'est effectué.

## Validation

```bash
go vet ./cmd/rush
go test -race -count=1 -v ./cmd/rush
go run ./cmd/rush -help
```

Les tests `httptest` simulent le serveur HTTP, testent 500 acheteurs pour 50 paires, 50 demandes du même acheteur, détectent un serveur qui autorise les doublons, et vérifient les bornes de concurrence et la conservation du stock. Ils ne remplacent pas une ruée réelle sur PostgreSQL. Pour les tests de toutes les phases, définir `TEST_DATABASE_URL` vers la base dédiée `_test`, puis `go test -race -count=1 ./...`.
