from typing import Annotated
from fastapi import Depends
async def call_credentials():
    return None
CallCredentialDep = Annotated[None, Depends(call_credentials)]
