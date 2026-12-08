"""Synchronous Python client for the Evuedit processing server."""

from .client import (
    EvueditAPIError,
    EvueditClient,
    EvueditEventStream,
    EvueditJob,
)

__all__ = [
    "EvueditAPIError",
    "EvueditClient",
    "EvueditEventStream",
    "EvueditJob",
]

__version__ = "0.1.2"
