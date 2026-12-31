#!/usr/bin/env bash
#
# Met à jour les dépendances. Contrat :
#   - exécuté depuis la racine du clone, sans interaction ;
#   - MAJ_LEVEL vaut « minor » (respecter les contraintes de version) ou
#     « major » (les contraintes peuvent changer) ;
#   - ne modifie que les manifestes et les fichiers de verrouillage ;
#   - ne lance ni Git, ni tests, ni déploiement, ni sudo.
set -euo pipefail

case "${MAJ_LEVEL:?}" in
  minor)
    # Exemple : composer update --no-interaction --no-scripts
    echo "À compléter" >&2
    exit 1
    ;;
  major)
    echo "À compléter" >&2
    exit 1
    ;;
  *)
    echo "MAJ_LEVEL inconnu : $MAJ_LEVEL" >&2
    exit 1
    ;;
esac
