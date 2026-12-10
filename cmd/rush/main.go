package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"dropzone/internal/models"
)

type options struct {
	base, scenario                      string
	drop                                int64
	buyers, workers, authWorkers, stock int
	timeout                             time.Duration
}

func parseOptions(args []string) (options, error) {
	var o options
	fs := flag.NewFlagSet("rush", flag.ContinueOnError)
	fs.StringVar(&o.base, "url", "http://localhost:8080", "URL de votre API de test")
	fs.Int64Var(&o.drop, "drop", 0, "ID du drop existant (0 = création automatique)")
	fs.IntVar(&o.buyers, "buyers", 1000, "nombre d'acheteurs distincts")
	fs.IntVar(&o.workers, "workers", 200, "nombre maximal de requêtes simultanées")
	fs.IntVar(&o.authWorkers, "auth-workers", 4, "concurrence des inscriptions et connexions (bcrypt)")
	fs.IntVar(&o.stock, "stock", 100, "stock du nouveau drop classique")
	fs.StringVar(&o.scenario, "scenario", "both", "rush, duplicate ou both")
	fs.DurationVar(&o.timeout, "payment-timeout", 3*time.Minute, "temps maximal pour les paiements par scénario")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	u, err := url.Parse(o.base)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return o, fmt.Errorf("URL HTTP(S) de base invalide")
	}
	o.base = strings.TrimRight(o.base, "/")
	if fs.NArg() != 0 || o.drop < 0 || o.buyers < 1 || o.buyers > 10000 || o.workers < 1 || o.workers > 1000 || o.authWorkers < 1 || o.authWorkers > 64 || o.stock < 1 || o.stock > 10000 || o.timeout <= 0 || (o.scenario != "rush" && o.scenario != "duplicate" && o.scenario != "both") {
		return o, fmt.Errorf("paramètres invalides (voir -help)")
	}
	return o, nil
}

func run(ctx context.Context, o options) error {
	// Jetons et identifiants ne sont jamais affichés.
	c := newClient(o.base, max(o.workers, o.authWorkers))
	defer c.http.CloseIdleConnections()
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	suffix := hex.EncodeToString(random[:])
	password := "RushTest!" + suffix
	seller := os.Getenv("RUSH_SELLER_TOKEN")
	email, pass := os.Getenv("RUSH_SELLER_EMAIL"), os.Getenv("RUSH_SELLER_PASSWORD")
	if seller == "" && email != "" && pass != "" {
		var err error
		seller, err = c.login(ctx, email, pass)
		if err != nil {
			return err
		}
	}
	if seller == "" && o.drop > 0 {
		return fmt.Errorf("un drop existant nécessite RUSH_SELLER_TOKEN ou RUSH_SELLER_EMAIL et RUSH_SELLER_PASSWORD")
	}
	if seller == "" {
		a, err := c.register(ctx, "rush-seller-"+suffix+"@example.com", password, "seller")
		if err != nil {
			return err
		}
		seller = a.Token
	}
	var existing models.Drop
	if o.drop > 0 {
		if err := c.expect(ctx, "GET", dropPath(o.drop), "", nil, &existing, 200); err != nil {
			return err
		}
		if existing.ID != o.drop || existing.InitialStock < 1 {
			return fmt.Errorf("drop invalide")
		}
		initial, err := c.stats(ctx, seller, o.drop)
		if err != nil {
			return err
		}
		if err = checkInvariant(initial); err != nil {
			return err
		}
		if existing.Status != models.DropLive || initial.Remaining != initial.InitialStock || initial.InitialStock != existing.InitialStock {
			return fmt.Errorf("choisir un drop live sans commandes actives")
		}
	}
	n := o.buyers
	if o.scenario == "duplicate" {
		n = 1
	} else if o.scenario == "both" {
		n++
	}
	buyers := make([]account, n)
	errs := make([]error, n)
	started := time.Now()
	fmt.Printf("Préparation de %d acheteurs (bcrypt, hors benchmark)...\n", n)
	parallel(n, o.authWorkers, func(i int) {
		buyers[i], errs[i] = c.register(ctx, fmt.Sprintf("rush-%s-%d@example.com", suffix, i), password, "buyer")
	})
	for i, err := range errs {
		if err != nil {
			return fmt.Errorf("préparation acheteur %d : %w", i, err)
		}
	}
	fmt.Printf("%d acheteurs créés et connectés en %v\n", n, time.Since(started).Round(time.Millisecond))
	if o.scenario != "duplicate" {
		drop := existing
		if o.drop == 0 {
			var err error
			drop, err = c.createDrop(ctx, seller, "Rush "+suffix, o.stock)
			if err != nil {
				return err
			}
		}
		expected := o.buyers
		if drop.InitialStock < int64(expected) {
			expected = int(drop.InitialStock)
		}
		if err := runScenario(ctx, c, seller, drop, buyers[:o.buyers], o.workers, expected, o.timeout); err != nil {
			return err
		}
	}
	if o.scenario != "rush" {
		fmt.Println("\nScénario : un seul acheteur, 50 demandes concurrentes")
		drop := existing
		if o.drop == 0 || o.scenario == "both" {
			var err error
			drop, err = c.createDrop(ctx, seller, "Rush doublons "+suffix, 50)
			if err != nil {
				return err
			}
		}
		if drop.InitialStock < 50 {
			return fmt.Errorf("scénario doublons : prévoir au moins 50 paires pour isoler la règle d'unicité")
		}
		same := make([]account, 50)
		for i := range same {
			same[i] = buyers[len(buyers)-1]
		}
		if err := runScenario(ctx, c, seller, drop, same, min(50, o.workers), 1, o.timeout); err != nil {
			return err
		}
	}
	fmt.Println("RUSH VALIDÉ : tous les scénarios demandés sont conformes.")
	return nil
}

func main() {
	o, err := parseOptions(os.Args[1:])
	if err == flag.ErrHelp {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err = run(ctx, o); err != nil {
		fmt.Fprintln(os.Stderr, "RUSH ÉCHEC :", err)
		os.Exit(1)
	}
}
