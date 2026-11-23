import os

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


@pytest.fixture(scope="session")
def ray_cluster():
    """Arranca Ray una vez; solo lo usan los tests que lo piden."""
    import ray

    # Los workers son otros procesos: también tienen que encontrar `concur`.
    os.environ["PYTHONPATH"] = ROOT
    ray.init(num_cpus=2, logging_level="ERROR")
    yield
    ray.shutdown()
