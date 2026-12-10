# Guide de soutenance

## Démonstration

1. Présenter le besoin : 100 paires, 1 000 acheteurs, jamais de survente. Montrer les couches et les tables.
2. Inscrire et connecter un seller, créer un drop (OpenAPI ou curl). Montrer le JWT Bearer et le code 403 pour un buyer sur une route seller.
3. Lancer Rush avec 1 000 acheteurs et 200 workers HTTP ; montrer 100 réponses 201 et 900 conflits sur un drop de 100 paires, puis les paiements et l'invariant. Le deuxième scénario montre exactement 1 réponse 201 pour 50 demandes du même acheteur.
4. Relancer avec TTL 5s pour montrer l'expiration et la remontée du stock. Montrer les scénarios HTTP paiement accepté/refusé.
5. Montrer `go vet ./...`, `go test -race -count=1 ./...` avec `TEST_DATABASE_URL` réellement renseignée, et un arrêt propre. Voir `scripts/demo.sh` et README pour automatiser la démo ; conserver les logs.

Préparer les comptes et les migrations avant la soutenance si nécessaire. Sur le T480, l'inscription/connexion des 1 001 buyers a pris 82,005 s lors d'un test ; pour une démo courte utiliser 50 buyers, puis présenter le log réel de 1 000. Le simulateur crée ses propres comptes et drops ; pas de réutilisation automatique des comptes existants.

## Questions possibles

**Pourquoi Go ?** `net/http` traite des requêtes concurrentes ; les goroutines sont légères et les channels simplifient la distribution du travail. La concurrence n'est pas automatiquement la parallélisation ; les goroutines peuvent attendre des verrous ou des I/O.

**Pourquoi deux protections de stock ?** Le mutex par drop évite des conflits locaux et préserve le parallélisme entre drops. PostgreSQL protège les transactions et plusieurs processus. Retirer seulement le mutex Go ne suffit pas à provoquer une survente tant que les protections SQL restent correctes.

**Pourquoi `SELECT FOR UPDATE` ?** Il verrouille la ligne du drop jusqu'à la fin de la transaction ; lire le stock, créer la commande et décrémenter le stock sont atomiques. Tous les chemins de modification prennent le drop avant la commande pour limiter les interblocages.

**Pourquoi UNIQUE (drop_id, buyer_id) ?** Le contrôle dans l'application seul souffrirait de races entre deux instances. La base interdit la deuxième ligne, même après un état terminal ; c'est un choix métier documenté.

**Pourquoi un channel plutôt qu'une goroutine par paiement ?** Un pool borné contrôle le nombre de traitements en parallèle. Le dispatcher remplit le channel, les workers consomment les jobs. Si le channel est plein, l'état pending en base permet de reprendre sans bloquer sur le channel.

**Pourquoi HTTP 202 ?** Le serveur a enregistré une demande durable, mais son résultat n'est pas encore connu. Le client relit `GET /orders/{id}`. Une transaction ne doit pas rester ouverte pendant la simulation de délai aléatoire.

**Si le paiement échoue ?** La transition `payment_pending -> payment_failed` et l'incrément du stock sont une transaction. Une répétition ne peut pas rendre une deuxième paire.

**Si le processus est arrêté ?** SIGINT/SIGTERM déclenche `http.Server.Shutdown`. La goroutine d'expiration est annulée ; le dispatcher ferme le channel et les workers finissent les jobs en file. Les demandes pending non traitées sont reprises au redémarrage. Un crash peut répéter une simulation, mais le statut final ne change qu'une fois.

**Pourquoi un ticker et pas un timer par commande ?** Un ticker périodique interroge PostgreSQL et fonctionne aussi après redémarrage. Les commandes expirées sont revérifiées sous verrou. Un paiement tardif est refusé même avant la mise à jour par le ticker.

**Bcrypt et JWT ?** Bcrypt produit un hash lent et salé ; la comparaison ne nécessite pas de retrouver le mot de passe original. Le JWT est signé en HS256, contient le sujet, le rôle et les dates, et n'est pas chiffré. Le middleware vérifie signature, expiration, `iat`, sujet et rôle ; le service/repository vérifie le propriétaire.

**Pourquoi `-race` ?** Il détecte les accès concurrents non synchronisés observés pendant les tests Go. Il ne prouve ni l'absence de toute race ni la cohérence SQL ; les tests d'intégration et l'invariant sont complémentaires.

**Comment mesurer les performances ?** Rush sépare préparation bcrypt, réservations et paiements. P95 signifie que 95 % des durées observées sont inférieures ou égales à cette valeur (méthode du rang supérieur). Le débit du grand scénario est 387,1 req/s ; ne pas confondre avec les tests HTTP fictifs.

**Que faire pour la production ?** TLS, limitation de débit et de ressources, suivi des erreurs, sauvegardes, migrations coordonnées, véritable intégration bancaire idempotente, protection contre l'énumération temporelle des comptes et audit sécurité. Ce projet est pédagogique.

## Fichiers à maîtriser par les deux membres

`cmd/api/main.go`, `internal/middleware/auth.go`, `internal/services/{orders,drop_locks,payment,expiration}.go`, `internal/repositories/{drop,order,payment,expiration}.go`, migrations, `cmd/rush/{main,client,rush}.go`. Expliquer un parcours HTTP complet, une transaction, un test concurrent et la différence entre les erreurs 401, 403, 404, 409 et 422. Vérifier également l'accès au dépôt partagé par le compte demandé dans le sujet (`hellodamien`) ; l'invitation reste à effectuer/vérifier par l'équipe.
