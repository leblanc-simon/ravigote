# Ravigote

CLI qui met à jour les dépendances d'une liste de projets : elle lance un script de mise à jour et les tests dans ses propres clones, pousse une branche et ouvre la merge request.

Claude écrit le script une fois par projet, en lecture seule. Vous le relisez et le validez. Ravigote le rejoue ensuite sans IA.

> **État** : la livraison s'arrête à la MR. Le merge automatique quand la CI est verte (`until: merge`) n'est pas encore développé ; ces projets s'arrêtent à la MR, avec un avertissement.

## Installation

Prérequis : Go 1.27 (pour compiler), `git`, `bash`, un accès SSH ou HTTPS sans question à vos dépôts. Facultatifs : [Claude Code](https://claude.com/claude-code) 2.1.358 ou plus récent pour générer les scripts, Docker pour isoler l'exécution.

```bash
go build -o ravigote . && install -m 755 ravigote ~/.local/bin/
```

## Premier projet, pas à pas

1. Ajouter le projet, par son URL ou par le chemin d'un dépôt local :

   ```bash
   ravigote add ~/dev/mon-projet --test "composer install && composer test" --tag symfony
   ```

2. Faire écrire le script, le relire et l'accepter :

   ```bash
   ravigote script mon-projet
   ```

   Avant d'accepter, « Discuter avec Claude » permet de poser une question ou de demander un changement, autant de fois que nécessaire. Claude reste en lecture seule et seul le script accepté est enregistré. Chaque message est un nouvel appel, limité par `max_budget_usd` ; le coût cumulé est affiché. La discussion n'est pas conservée.

   Sans Claude, `ravigote script mon-projet --edit` part d'un modèle.

3. Simuler. Rien n'est commité ni poussé :

   ```bash
   ravigote check mon-projet
   ```

4. Fournir le jeton, puis lancer la mise à jour :

   ```bash
   export GITLAB_TOKEN=…
   ravigote update mon-projet
   ```

Avec un cron : `ravigote update --tag symfony`. Le code de sortie est non nul si au moins un projet a échoué.

## Configuration

`~/.config/ravigote/config.yaml`, modifiable à la main. Les commandes conservent vos commentaires.

```yaml
branch: ravigote/deps
parallel: 2
timeout: 30m # par projet, script et tests compris
ci_timeout: 45m # réservé au futur merge

claude:
  model: "" # vide : modèle par défaut
  max_budget_usd: 1

forges:
  gitlab.example.com:
    type: gitlab
    token_env: GITLAB_TOKEN # nom de la variable, jamais le jeton
    # api: https://gitlab.example.com/api/v4   (facultatif)

projects:
  - name: mon-projet
    url: git@gitlab.example.com:groupe/mon-projet.git
    target: main
    image: "" # image Docker ; vide : exécution sur l'hôte
    test: composer install && composer test
    tags: [symfony]
    until: mr # branch | mr
```

| Contenu | Emplacement |
|---|---|
| Scripts | `~/.config/ravigote/scripts/<nom>.sh` |
| Clones de travail | `~/.cache/ravigote/repos/<nom>` |
| Derniers résultats | `~/.local/state/ravigote/state.json` |
| Logs | `~/.local/state/ravigote/logs/<nom>-<date>.log` |

`XDG_CONFIG_HOME`, `XDG_CACHE_HOME` et `XDG_STATE_HOME` sont respectées. Les logs ne sont pas purgés.

Si l'hôte de l'URL est un alias de votre `~/.ssh/config`, renseignez `api` : l'adresse de l'API ne peut pas en être déduite.

## Droits des jetons

Le push utilise votre accès Git habituel. Le jeton ne sert qu'à chercher et à ouvrir la MR.

| Forge | Droits |
|---|---|
| GitLab | Portée `api`, avec un rôle Developer ou supérieur sur le projet |
| GitHub, jeton *fine-grained* | « Pull requests : read and write » sur les dépôts concernés |
| GitHub, jeton classique | `repo` |

Un jeton n'est jamais partagé d'office entre deux hôtes : le premier GitLab ajouté lit `GITLAB_TOKEN`, les suivants `GITLAB_TOKEN_<HÔTE>`.

## Risques d'exécution

**Sans `image`, le script et les tests s'exécutent avec tous vos droits.** Installer ou tester des dépendances peut exécuter du code tiers, qui pourrait alors lire vos fichiers, utiliser votre agent SSH ou inspecter vos autres processus. Ravigote retire les jetons de l'environnement qu'il transmet, mais ce n'est pas un cloisonnement.

**Avec `image`**, ils s'exécutent dans un conteneur jetable, avec votre identifiant d'utilisateur, le clone monté sur `/work` et `.git` en lecture seule. Le réseau reste ouvert. L'image doit contenir `bash` et les outils du projet.

**Relisez toujours le script proposé** : le contenu du dépôt peut influencer Claude. Aucune option ne permet de sauter cette étape. Un script qui contient des caractères invisibles est refusé.

Les logs contiennent la sortie du script et des tests. Les jetons des forges y sont masqués, pas les autres secrets que vos commandes afficheraient.

## Garanties

- Votre dossier de travail n'est jamais modifié.
- Si la branche distante contient un commit sans la mention `Ravigote: minor` ou `Ravigote: major`, elle n'est pas touchée. Un commit poussé pendant l'exécution fait échouer le push.
- Seuls les fichiers déjà suivis sont commités ; les nouveaux fichiers sont signalés.
- Tests en échec : rien n'est commité ni poussé.

## Choix faits là où le cahier des charges laissait une marge

- **Pas de commande de test** : `update` refuse de livrer. `test: "true"` l'autorise explicitement. `check` continue et le signale.
- **Pas de script** : compte comme un échec pour le code de sortie, afin qu'un cron ne l'ignore pas.
- **`check`** ne modifie pas le « dernier résultat », qui reste celui de `update`.
- **`remove`** conserve le script, le clone et les logs. `add` prévient si un script existe déjà pour le nom choisi.
- **`until`** vaut `mr` par défaut.
- **MR existante** : elle est réutilisée sans modifier sa description, que vous avez pu retoucher. Après un passage à `--major`, la description peut donc encore indiquer `minor` ; la mention du commit fait foi.
- **Plus rien à mettre à jour alors qu'une ancienne branche existe** : elle est signalée, pas supprimée.
- **Script ou tests qui utilisent Git** (commit, index) : le projet s'arrête en erreur.
- **Sous-modules** : ni initialisés, ni mis à jour. Leurs dossiers sont vidés, car un dépôt piégé placé là par un script pourrait faire exécuter une commande par Git sur l'hôte.
- **Conteneur** : `HOME=/tmp` est défini en plus de `MAJ_LEVEL`, car les gestionnaires de paquets ont besoin d'un dossier personnel accessible en écriture. Aucune autre valeur n'est transmise.
- **Identifiants dans une URL** : retirés par `add`, refusés dans la configuration.
- **`--scan`** ignore les dossiers `node_modules` et `vendor`, ainsi que les worktrees et les sous-modules.

## Développement

```bash
gofmt -l . && go vet ./... && go test ./...
```

Les tests n'utilisent que des dépôts temporaires, un faux `claude`, un faux `docker` et une forge simulée. Les textes affichés sont dans `internal/i18n/locales/fr.yaml`, avec des clés en anglais.
