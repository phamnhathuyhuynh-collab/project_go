# Note d’architecture — DropZone

## Organisation

```mermaid
flowchart TD
  R[cmd/rush] -->|HTTP + JWT| A[cmd/api - net/http]
  C[Client REST] --> A
  A --> M[Middleware JWT et rôles]
  M --> H[Handlers JSON]
  H --> S[Services métier]
  S --> D[Repositories database/sql]
  D --> P[(PostgreSQL 17)]
  S --> Q[Dispatcher - channel borné]
  Q --> W[Pool de workers]
  W --> D
  E[Goroutine expiration - ticker] --> D
```

Les handlers contrôlent les entrées HTTP, traduisent les erreurs et appellent les services. Les services définissent les règles métier et dépendent d'interfaces ; les repositories exécutent les requêtes SQL paramétrées. Les modèles sont partagés, sans dépendance au serveur HTTP. Le driver pgx fournit PostgreSQL à `database/sql`. `cmd/migrate` applique les migrations et `cmd/rush` utilise uniquement les routes HTTP.

## Données et états

```mermaid
erDiagram
 USERS ||--o{ DROPS : vend
 USERS ||--o{ ORDERS : reserve
 DROPS ||--o{ ORDERS : concerne
 USERS {
 bigint id PK
 string email UK
 string password_hash
 string role
 }
 DROPS {
 bigint id PK
 bigint seller_id FK
 bigint price_cents
 bigint initial_stock
 bigint available_stock
 timestamp opens_at
 timestamp closes_at
 }
 ORDERS {
 bigint id PK
 bigint drop_id FK
 bigint buyer_id FK
 string status
 timestamp reserved_at
 timestamp paid_at
 }
```

```mermaid
stateDiagram-v2
 [*] --> reserved: stock -1
 reserved --> payment_pending: POST pay avant TTL
 reserved --> cancelled: POST cancel / stock +1
 reserved --> expired: ticker / stock +1
 payment_pending --> paid: succès / stock inchangé
 payment_pending --> payment_failed: refus / stock +1
```

L'index unique `(drop_id, buyer_id)` s'applique à tous les statuts. Le prix est en centimes. Le statut du drop est calculé à partir de l'ouverture, fermeture éventuelle et stock. Les dates de paiement sont renseignées seulement en cas de succès. Le TTL est global et calculé à partir de `reserved_at`, pas enregistré par commande : une modification de configuration affecte aussi les réservations anciennes.

## Argument de sûreté : absence de survente

Pour chaque drop, posons `R = réservées`, `P = en paiement`, `V = payées`, `S = stock disponible`, `I = stock initial`. À la création, R=P=V=0 et S=I. L'invariant est `R + P + V + S = I`, avec des compteurs non négatifs.

| Transition atomique | Effet |
|---|---|
| réserver | R+1, S−1, seulement si S>0 et drop live |
| commencer le paiement | R−1, P+1 |
| paiement réussi | P−1, V+1 |
| paiement refusé | P−1, S+1 |
| annuler / expirer | R−1, S+1 |

Chaque transition conserve la somme. La modification du stock et celle de la commande se font dans une même transaction. Une erreur entraîne un rollback. Toutes les transitions de stock et paiement acquièrent le verrou PostgreSQL du drop (`SELECT ... FOR UPDATE`) avant de modifier la commande. Le statut est revérifié dans le `WHERE` de l'UPDATE ; une seule transition depuis un état donné réussit, empêchant la double restitution. Les contraintes imposent `0 ≤ available_stock ≤ initial_stock`, et l'unicité de la commande empêche deux achats simultanés du même buyer. Avant ouverture seulement, une modification du stock initial préserve les quantités déjà allouées. La finalisation relit l'heure PostgreSQL et les champs interdépendants après le verrou lors d'un PATCH/DELETE. Les opérations arbitraires hors API (écritures SQL manuelles) ne sont pas couvertes par cet argument.

Le service de commandes possède un registre de `sync.Mutex` par drop, avec compteur de références incluant les goroutines en attente. Il supprime l'entrée à zéro référence. Les drops différents ne se bloquent pas au niveau du service. Le mutex Go ne suffit pas entre plusieurs processus et ne couvre pas seul toutes les transitions ; PostgreSQL reste la protection commune. L'ordre des verrous est toujours drop puis commande. `sync.Mutex.Lock` n'est pas annulable : le contexte est contrôlé après l'acquisition. Le pool SQL est limité à 20 connexions.

## Paiement et arrêt

1. `POST /orders/{id}/pay` vérifie le propriétaire, le statut et le TTL dans une transaction. Il enregistre `payment_pending` avant le 202. Une notification non bloquante réveille le dispatcher.
2. Le dispatcher relit les identifiants pending (ticker 100 ms), évite les doublons locaux via une map protégée et envoie dans un `chan PaymentJob` borné. Le canal plein ne fait pas perdre la commande : PostgreSQL contient le travail à reprendre.
3. N workers lisent le canal, attendent aléatoirement 300 à 900 ms et simulent le résultat. La probabilité de refus est configurable (10 % par défaut). Le contexte de la requête HTTP n'est pas utilisé pour le travail ultérieur.
4. La transaction finale est idempotente. En cas d'erreur SQL, la commande reste pending et est relue ; au redémarrage, la base permet de reprendre les demandes. Deux processus peuvent simuler le même travail, mais un seul finalise en base. Pas de garantie exactement-une-fois de la simulation, ni de paiement bancaire réel.
5. SIGINT/SIGTERM → `http.Server.Shutdown` (10 s pour les requêtes HTTP) → arrêt de la goroutine expiration → arrêt du dispatcher → fermeture du canal → `WaitGroup` attend les jobs déjà en file → fermeture SQL. Les jobs pending non placés dans le canal restent en base. Le drainage des workers peut durer plus de 10 s ; ce délai n'est pas la durée totale garantie de l'arrêt.

## Expiration

Une goroutine effectue un passage au démarrage puis à chaque ticker. Elle sélectionne jusqu'à 100 commandes `reserved` échues, puis vérifie de nouveau le délai et le statut après le verrou du drop. L'horloge est celle de PostgreSQL. `pay` et `cancel` refusent un dépassement de TTL même si le balayage n'a pas encore eu lieu. Une commande `payment_pending` n'expire plus par ce mécanisme. Le retour effectif du stock dépend du balayage et de la contention. `Shutdown` annule les requêtes SQL de la goroutine et attend sa fin.

## Validation et limites

Tests unitaires (fakes), tests HTTP `httptest`, tests PostgreSQL sur base `_test`, race detector et Rush réel. Rush vérifie les compteurs avant/après la ruée et après les paiements ; les instantanés ne remplacent pas la preuve des transitions. Les résultats se trouvent dans [benchmark.md](benchmark.md). Les déploiements réels nécessiteraient rate limiting (notamment bcrypt), TLS, sauvegardes, observabilité, une file de paiement distribuée avec idempotence externe et une stratégie de migrations concurrentes. Les listes COUNT et SELECT ne constituent pas une photographie transactionnelle unique sous trafic concurrent. Les scans périodiques pourraient être optimisés par des index partiels à plus grande échelle. Le contrôle `/health` ne teste pas la disponibilité SQL à chaque appel.
