import os

import mlflow
from transformers import Trainer, TrainingArguments

with mlflow.start_run(run_id=os.environ["MLFLOW_RUN_ID"]):
    args = TrainingArguments(output_dir="/tmp/out", report_to=["mlflow"])
    Trainer(args=args).train()
