# Concur

**Write together. Stay in sync.**
Collaborative Document Editor.

Concur es un editor de texto colaborativo distribuido. Cada participante tiene su
propia réplica del documento: las ediciones se aplican al momento en la réplica
local, se puede seguir escribiendo sin conexión y, al reconectar, las réplicas
intercambian sus cambios y terminan con el mismo texto.

Proyecto final de Sistemas Distribuidos 2026 (MatCom, Universidad de La Habana),
tema P15: editor colaborativo offline distribuido.

## Estado

En construcción. Fase 1: prototipo sobre Ray Core.

## Requisitos

- Linux (probado en Ubuntu 24.04 sobre WSL2).
- Python 3.12 con el módulo `venv` (`sudo apt install python3.12-venv`).

## Instalación

Desde la raíz del repositorio:

```sh
python3 -m venv ~/.venvs/concur
source ~/.venvs/concur/bin/activate
pip install -r requirements.txt
```

El entorno virtual puede ir en cualquier ruta. En WSL conviene que esté dentro
del sistema de archivos de Linux y no en `/mnt/...`, porque ahí la instalación
es mucho más lenta.

## Estructura

```
concur/     código del sistema
web/        página web del cliente
scripts/    guiones para levantar el sistema y lanzar experimentos
tests/      tests deterministas
docs/       documentación: CONTRATO.md (lo que el sistema garantiza), ARQUITECTURA.md
            (cómo está construido y de qué parte de Ray depende), DEPENDENCIAS.md
            (qué provee Ray y qué hay que construir sin él), EXPERIMENTOS.md y
            PUERTA_DE_SALIDA.md (respuestas de cierre de la Fase 1 y preguntas abiertas)
```
