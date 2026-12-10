# Phase 5 — Gestion des commandes

Routes (JWT Bearer requis) :

| Route | Autorisation | Succès |
| --- | --- | --- |
| POST /drops/{id}/orders | buyer | 201 |
| GET /orders/{id} | acheteur propriétaire | 200 |
| GET /me/orders?page=1&limit=20 | authentifié | 200 |
| POST /orders/{id}/cancel | acheteur propriétaire, commande reserved | 200 |

Une réservation ne nécessite pas de corps JSON. Une annulation rend une paire au stock.
Les erreurs sont au format JSON existant : 400 (identifiant/pagination), 401, 403, 404, 409 (drop indisponible, doublon ou statut incompatible).

Le service possède un mutex unique pour les réservations et annulations. Il sérialise aussi les opérations concernant des drops différents : simple pour cette phase, mais à optimiser si nécessaire. Le verrou PostgreSQL sur la ligne du drop et la transaction protègent également les opérations concurrentes de plusieurs instances. La réservation crée la commande et décrémente le stock atomiquement ; l'annulation conditionnelle ne restitue le stock qu'une fois. L'index unique existant interdit de recommander sur le même drop même après annulation. Aucun changement de schéma n'est nécessaire.

Les phases de paiement asynchrone et d'expiration automatique ne sont pas incluses. Les transitions futures devront conserver le même ordre de verrouillage (drop puis commande) lorsque les deux lignes sont modifiées.

## Validation

Depuis la racine du dépôt, avec les variables locales chargées :

```bash
set -a; source .env; set +a
go vet ./...
go test -race -count=1 -v ./...
go test -race -count=1 -v ./internal/repositories -run TestPostgresOrderConcurrency
```

Le test de concurrence utilise `TEST_DATABASE_URL` (base suffixée `_test`), crée son propre schéma temporaire et le supprime à la fin. Il teste directement le repository, sans le mutex Go, pour vérifier la protection SQL de 500 acheteurs sur 50 paires, 50 demandes d'un seul acheteur et 50 annulations concurrentes. Le test exige PostgreSQL et les droits de création d'un schéma dans la base de test.
