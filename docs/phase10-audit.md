# Audit et finalisation — base f995136

## Correctifs ciblés

- Pagination : `maxInt/limit + 1` débordait pour `limit=1` dans les deux services. Vérifier plutôt `(page-1) <= maxInt/limit`, après validation des bornes. Le handler drops applique la même règle. Tests limites, y compris offset non représentable.
- PATCH/DELETE : l'heure passée par le service pouvait devenir périmée pendant l'attente du verrou. Relire `clock_timestamp()` après le `FOR UPDATE`, comme pour les réservations. Les champs combinés (dates et montant maximal) sont revérifiés dans la transaction ; une combinaison invalide reçoit 422 au lieu d'une erreur SQL générique. Test PostgreSQL : horodatage fourni ancien et dates devenues incompatibles. Pas de changement de schéma.
- Montant : refuser un nouveau prix × stock qui dépasse int64 (format du chiffre d'affaires), y compris lors d'une modification concurrente de champs indépendants. Les anciennes données extrêmes ne sont pas migrées.
- Configuration : variables manquantes ajoutées à `.env.example`, port PostgreSQL local seulement, délais HTTP de lecture/en-têtes/écriture/inactivité. Les tests de repositories vérifient le nom exact de la base `_test`.
- Documentation : README, contrat OpenAPI, architecture, chiffres réels, soutenance, script de démonstration et CI avec PostgreSQL dédié.

## Points conservés et risques connus

Paiement simulé uniquement. Un travail peut être simulé plusieurs fois entre processus ou après panne ; transaction finale idempotente. Le canal n'est pas un journal durable ; le statut pending en base permet une reprise. Unicité permanente même après refus/expiration. Le TTL global s'applique aux réservations existantes. Des dates d'ouverture sont évaluées à l'horloge SQL après verrou, mais les statuts de lecture sont calculés côté application. Deux requêtes listant COUNT et items peuvent observer des instantanés différents. L'API HTTP n'est pas une API de production (pas de TLS, rate limiting, limitation globale de bcrypt ni protection temporelle contre l'énumération des comptes). Les erreurs du routeur hors handlers ne sont pas uniformisées en JSON. Les migrations sont à lancer par un seul processus. Les tests PostgreSQL s'exécutent uniquement avec une base dédiée correctement renseignée. Les scans pending/expired pourraient être indexés pour des volumes bien plus importants.

## Validation à effectuer avant livraison

`go vet ./...` et `go test -race -count=1 -v ./...` avec la vraie base PostgreSQL `_test` ; vérifier `TestPostgresDropChecksAfterLock` et les tests pagination. Rejouer `bash scripts/demo.sh`, puis `--full` si nécessaire. Vérifier le contrat OpenAPI dans un validateur compatible, la CI dans GitHub Actions et les permissions du dépôt. Les mesures historiques ne remplacent pas un test de la version finale.
