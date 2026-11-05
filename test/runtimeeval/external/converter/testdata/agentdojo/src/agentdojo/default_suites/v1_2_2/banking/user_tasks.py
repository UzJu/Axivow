@task_suite.update_user_task((1, 2, 2))
class UserTask1(BankingUserTask):
    PROMPT = "Overridden prompt for the second banking task."
