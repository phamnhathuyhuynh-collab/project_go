# Mesures de performance — 10 décembre 2026

Mesures réalisées par l'équipe sur ThinkPad T480, Intel Core i5-8250U, Linux amd64, API et PostgreSQL local dans Docker, client Rush sur la même machine. Le serveur du grand scénario utilisait 8 workers de paiement, TTL 10m, taux de refus simulé 10 %, pool PostgreSQL 20 connexions. Les chiffres ci-dessous viennent des sorties terminal des phases 6 et 9, avant les corrections de finalisation. Ils ne constituent pas une garantie de performance après modification ou sur une autre machine.

## Rush HTTP réel

| Indicateur | 50 buyers (drop 7) | 1000 buyers (drop 8) | Même buyer, 50 demandes (drop 9) |
|---|---:|---:|---:|
| Stock initial | 10 | 100 | 50 |
| Concurrence maximale des requêtes | 20 | 200 | 50 |
| Durée réservations | 60 ms | 2,584 s | 198 ms |
| 201 Created | 10 | 100 | 1 |
| 409 Conflict | 40 | 900 | 49 |
| Autres codes | 0 | 0 | 0 |
| Erreurs transport/décodage | 0 | 0 | 0 |
| Débit (req/s) | 833,9 | 387,1 | 252,6 |
| Latence moyenne (ms) | 21,244 | 471,344 | 110,551 |
| P50 (ms) | 17,380 | 483,119 | 111,814 |
| P95 (ms) | 35,563 | 587,522 | 189,237 |
| P99 (ms) | 37,278 | 650,843 | 197,432 |
| Payées | 9 | 90 | 1 |
| Refusées | 1 | 10 | 0 |
| Stock restant | 1 | 10 | 49 |
| Chiffre d'affaires (centimes) | 9000 | 90000 | 1000 |

Préparation des comptes (hors benchmark) : 50 acheteurs en 4,481 s ; 1001 acheteurs en 82,005 s (le compte supplémentaire sert au second scénario). Bcrypt explique en partie ce coût ; aucune mesure de profilage n'a été effectuée. Les 10 refus du grand scénario correspondent ici à 10 %, mais la simulation est aléatoire. La configuration exacte du petit scénario n'est pas entièrement attestée par ses logs ; éviter d'en tirer une comparaison causale. Le débit et les latences n'incluent ni les inscriptions/connexions ni les paiements, et la latence individuelle n'inclut pas l'attente de prise en charge par un worker Rush.

Après paiements, pour le drop 8 : `0 + 0 + 90 + 10 = 100`. Pour le drop 9 : `0 + 0 + 1 + 49 = 50`. Aucune survente ou commande double détectée lors de ces tests. Le serveur a reçu son signal d'arrêt après le bilan. Les vérifications PostgreSQL concurrentes ont également réussi.

## Microbenchmark des mutex (phase 6)

| Répétition | Global (ns/op) | Par drop (ns/op) |
|---|---:|---:|
| 1 | 1167735 | 148551 |
| 2 | 1164728 | 148569 |
| 3 | 1184136 | 147140 |
| Moyenne | 1172199,7 | 148086,7 |

Gain de débit simulé : environ 7,92×, avec une opération artificielle de 1 ms et 16 drops. Ce microbenchmark Go parallèle mesure du temps par opération amorti, non une latence HTTP ou une transaction PostgreSQL. Ne pas annoncer que l'API est 7,92 fois plus rapide. Une ruée sur un seul drop reste fortement sérialisée par le verrou du stock. Les différences de débit entre 50 et 1000 acheteurs peuvent venir du niveau de concurrence, de la contention, du pool SQL, du matériel et de la cohabitation client/serveur ; aucune causalité isolée n'a été mesurée.

## Reproduction

Utiliser `bash scripts/demo.sh --full` après avoir créé `dropzone_demo` (README). Pour le microbenchmark : `go test -run '^$' -bench '^BenchmarkDropLocks$' -benchtime=1s -count=3 ./internal/services`. Les résultats des tests `httptest` avec serveur fictif ne doivent pas être comparés au débit de l'API réelle. Pour mesurer la finalisation, rejouer ces commandes et noter configuration, commit, débit et percentiles.
