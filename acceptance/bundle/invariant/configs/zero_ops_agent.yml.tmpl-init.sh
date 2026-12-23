#!/bin/bash

if [[ "$CURRENT_USER_NAME" == *@* ]]; then
    export ZERO_OPS_IDENTITY_FIELD=user_name
else
    export ZERO_OPS_IDENTITY_FIELD=service_principal_name
fi
