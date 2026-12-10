# Phase 8 — Expiration des réservations

Configuration : `RESERVATION_TTL` (5m par défaut, de 1ms à 24h) et `EXPIRATION_INTERVAL` (250ms par défaut, de 10ms à 1m), durées Go avec précision à la microseconde. Pour une démonstration : `RESERVATION_TTL=5s EXPIRATION_INTERVAL=100ms`. Les instances de l'API qui partagent une base doivent utiliser le même TTL. Le TTL s'applique à toutes les commandes encore `reserved`, y compris celles créées avant le démarrage : raccourcir ce délai peut donc expirer d'anciennes réservations. Ne pas utiliser la base de production pour la démo.

La goroutine d'expiration lance un premier passage au démarrage puis un `time.Ticker`. Elle recherche au plus 100 identifiants de commandes échues par passage, sans verrou de ligne pendant la recherche. Pour chacune, une transaction prend le verrou du drop puis effectue une transition conditionnelle `reserved -> expired` et restitue une paire. Si l'écriture du stock échoue, toute la transaction est annulée. La date de référence est `clock_timestamp()` de PostgreSQL, contrôlée après acquisition du verrou. Les opérations concurrentes de différentes instances restent protégées par PostgreSQL.

`BeginPayment` et `Cancel` contrôlent également le délai après le verrou du drop, dans leur UPDATE. Si le délai est déjà écoulé, ils renvoient le conflit existant (HTTP 409), même si le ticker n'a pas encore marqué la commande `expired`. Une commande `payment_pending` n'expire jamais via cette goroutine ; son paiement continue après le délai initial. Une commande terminale ne rend pas deux fois le stock. La règle d'unicité permanente par acheteur et drop est inchangée.

L'expiration n'est pas instantanée : une commande échue peut rester visible comme `reserved` pendant l'intervalle de balayage, voire plus en cas de contention ou de panne. Les tentatives de paiement et d'annulation tardives restent refusées. Aucune migration n'est nécessaire ; un index partiel sur les réservations pourrait être utile à plus grande échelle. Le service traite au plus 100 commandes par passage, chacune dans une transaction indépendante ; le débit réel dépend de PostgreSQL. L'arrêt annule les requêtes SQL d'expiration et attend la fin de la goroutine avant de fermer la base. Les commandes encore échues sont reprises au redémarrage.

## Validation

```sh
go vet ./...
go test -race -count=1 ./...
go test -race -count=1 -v ./internal/repositories -run TestPostgresExpiration
```

Les tests PostgreSQL utilisent la base dédiée `TEST_DATABASE_URL` et le schéma isolé de `orderTestDB`. Pour le test HTTP, arrêter les anciennes instances utilisant la même base locale, puis lancer une seule API :

```sh
PORT=18083 RESERVATION_TTL=5s EXPIRATION_INTERVAL=100ms PAYMENT_FAILURE_PERCENT=0 go run ./cmd/api
python3 scripts/test_phase8_http.py
```

La seconde commande s'exécute dans un autre terminal. Elle crée des comptes et commandes de test dans la base locale, vérifie l'expiration, la restitution unique, le refus de payer/annuler après le délai et la possibilité pour un autre acheteur de commander et payer. Les données de test restent en base.
